package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	decoder "github.com/next-exp/decoder_go/pkg"
)

var configuration decoder.Configuration

var (
	logger         Logger
	VerbosityLevel int
)

func init() {
	opts := &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}
	handlerStdOut := NewHandler(os.Stdout, opts)
	handlerStdErr := slog.NewJSONHandler(os.Stderr, opts)
	logger = Logger{
		InfoLog:  slog.New(handlerStdOut),
		ErrorLog: slog.New(handlerStdErr),
	}
}

func main() {
	configFilename := flag.String("config", "", "Configuration file path")
	flag.Parse()
	if err := run(*configFilename); err != nil {
		logger.Error(err.Error())
		os.Exit(1)
	}
}

func run(configFilename string) error {
	var err error
	configuration, err = LoadConfiguration(configFilename)
	if err != nil {
		return fmt.Errorf("reading configuration file: %w", err)
	}
	if configuration.Parallel && configuration.NumWorkers < 1 {
		return errors.New("parallel decoding requires at least one worker")
	}
	decoder.SetConfiguration(configuration)
	decoder.SetLogger(logger)

	VerbosityLevel = configuration.Verbosity
	if VerbosityLevel > 0 {
		logger.Info(fmt.Sprintf("Reading configuration file: %s", configFilename), "main")
		printConfiguration(configuration, logger)
	}

	dbConn, err := decoder.ConnectToDatabase(configuration.User, configuration.Passwd, configuration.Host, configuration.DBName)
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}
	defer dbConn.Close()

	file, err := os.Open(configuration.FileIn)
	if err != nil {
		return fmt.Errorf("opening file: %w", err)
	}
	defer file.Close()

	evtCount, runNumber := countEvents(file)
	if VerbosityLevel > 0 {
		n := numberOfEventsToProcess(evtCount, configuration.Skip, configuration.MaxEvents)
		logger.Info(fmt.Sprintf("Number of events: %d", n), "main")
	}
	if err := decoder.LoadDatabase(dbConn, runNumber); err != nil {
		return fmt.Errorf("loading database for run %d: %w", runNumber, err)
	}

	start := time.Now()
	if err := processFile(NewFileReader(file), openOutput); err != nil {
		return err
	}
	fmt.Printf("Total time: %d ms\n", time.Since(start).Milliseconds())
	return nil
}

type output interface {
	decoder.EventWriter
	io.Closer
}

func openOutput(path string) (output, error) {
	return decoder.NewWriter(path)
}

func processFile(reader *FileReader, open func(string) (output, error)) (err error) {
	closeOutput := func(w output, path string) {
		if closeErr := w.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing %q: %w", path, closeErr))
		}
	}
	writer, err := open(configuration.FileOut)
	if err != nil {
		return fmt.Errorf("opening %q: %w", configuration.FileOut, err)
	}
	defer closeOutput(writer, configuration.FileOut)
	var writer2 output
	if configuration.SplitTrg {
		writer2, err = open(configuration.FileOut2)
		if err != nil {
			return fmt.Errorf("opening %q: %w", configuration.FileOut2, err)
		}
		defer closeOutput(writer2, configuration.FileOut2)
	}

	write := func(event decoder.EventType) error {
		err := decoder.ProcessDecodedEvent(event, configuration, writer, writer2)
		if err == nil {
			return nil
		}
		var rejected *decoder.EventValidationError
		if errors.As(err, &rejected) {
			logger.Error(err.Error())
			return nil
		}
		return err
	}
	if configuration.Parallel {
		return processParallel(reader, configuration.NumWorkers, write)
	}
	for {
		header, data, err := reader.getNextEvent()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading event: %w", err)
		}
		if err := write(decodeEvent(data, header)); err != nil {
			return err
		}
	}
}

// Limit panic recovery to decoding. A writer failure may leave partial rows.
func decodeEvent(data []byte, header decoder.EventHeaderStruct) (event decoder.EventType) {
	defer func() {
		if r := recover(); r != nil {
			event.Error = true
			logger.Error(fmt.Sprintf("decoder recovered from panic on event %d: %v", decoder.EventIdGetNbInRun(header.EventId), r))
		}
	}()

	event, err := decoder.ReadGDC(data, header)
	if err != nil {
		logger.Error(fmt.Sprintf("error reading GDC data: %v", err))
		event.Error = true
	} else if event.Error && configuration.Discard {
		logger.Error(fmt.Sprintf("discarding event %d", event.EventID))
	}
	return event
}

// The reader stops at maxEvtCount valid events, including skipped events.
func numberOfEventsToProcess(fileEvtCount int, skipEvts int, maxEvtCount int) int {
	return max(0, min(maxEvtCount, fileEvtCount)-skipEvts)
}
