package main

import (
	"errors"
	"fmt"
	"io"
	"sync"

	decoder "github.com/next-exp/decoder_go/pkg"
)

type WorkerData struct {
	Data   []byte
	Header decoder.EventHeaderStruct
}

func processParallel(reader *FileReader, workers int, write func(decoder.EventType) error) error {
	jobs := make(chan WorkerData, workers)
	results := make(chan decoder.EventType, workers)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var readErr error
	wg.Add(1 + workers)
	go func() {
		defer wg.Done()
		defer close(jobs)
		for {
			header, data, err := reader.getNextEvent()
			if err != nil {
				if err != io.EOF {
					readErr = fmt.Errorf("reading event: %w", err)
				}
				return
			}
			select {
			case <-stop:
				return
			case jobs <- WorkerData{Data: data, Header: header}:
			}
		}
	}()
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for job := range jobs {
				select {
				case <-stop:
					return
				default:
					results <- decodeEvent(job.Data, job.Header)
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	// On failure stop the reader and drain in-flight results so workers can
	// finish sending before the output files are closed.
	var writeErr error
	for event := range results {
		if writeErr == nil {
			writeErr = write(event)
			if writeErr != nil {
				close(stop)
			}
		}
	}
	return errors.Join(writeErr, readErr)
}
