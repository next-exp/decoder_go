package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	decoder "github.com/next-exp/decoder_go/pkg"
)

type testOutput struct {
	writes, closes     int
	failAt             int
	writeErr, closeErr error
}

func (w *testOutput) WriteEvent(*decoder.EventType) error {
	w.writes++
	if w.writes == w.failAt {
		return w.writeErr
	}
	return nil
}

func (w *testOutput) Close() error {
	w.closes++
	return w.closeErr
}

// These tests leave detector flags off, so the real fixture
// goes through the decoder without needing a database.
func testReader(t *testing.T, cfg decoder.Configuration, repeats int) *FileReader {
	t.Helper()
	setMainConfig(t, cfg)
	old := decoder.GetConfiguration()
	decoder.SetConfiguration(cfg)
	decoder.SetLogger(logger)
	t.Cleanup(func() { decoder.SetConfiguration(old) })
	data, err := os.ReadFile(demoFixture)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "*.rd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	for i := 0; i < repeats; i++ {
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	return NewFileReader(f)
}

func TestProcessFileErrors(t *testing.T) {
	writeErr := errors.New("injected write failure")
	closeErr := errors.New("injected close failure")
	reject := &decoder.EventValidationError{EventID: 1, Err: errors.New("invalid layout")}
	for _, parallel := range []bool{false, true} {
		for _, tc := range []struct {
			name         string
			failAt       int
			write, close error
			wantWrites   int
		}{
			{"fatal write", 2, writeErr, nil, 2},
			{"close", 0, nil, closeErr, 32},
			{"write and close", 1, writeErr, closeErr, 1},
			{"reject then continue", 1, reject, nil, 32},
		} {
			t.Run(fmt.Sprintf("parallel=%t/%s", parallel, tc.name), func(t *testing.T) {
				cfg := decoder.Configuration{Parallel: parallel, NumWorkers: 2, MaxEvents: 100, WriteData: true, FileOut: "events.h5"}
				reader := testReader(t, cfg, 16)
				w := &testOutput{failAt: tc.failAt, writeErr: tc.write, closeErr: tc.close}
				err := processFile(reader, func(string) (output, error) { return w, nil })
				if errors.Is(err, writeErr) != (tc.write == writeErr) || errors.Is(err, closeErr) != (tc.close == closeErr) {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.write == reject && err != nil {
					t.Fatalf("validation rejection stopped decoding: %v", err)
				}
				if w.writes != tc.wantWrites || w.closes != 1 {
					t.Fatalf("writes=%d closes=%d, want %d and 1", w.writes, w.closes, tc.wantWrites)
				}
				if tc.write == writeErr && reader.EvtCount >= 31 {
					t.Error("reader consumed the entire file after fatal write")
				}
			})
		}
	}
}

func TestSplitOutputCleanup(t *testing.T) {
	openErr := errors.New("injected open failure")
	firstErr := errors.New("first close failure")
	secondErr := errors.New("second close failure")
	for _, failOpen := range []bool{false, true} {
		t.Run(fmt.Sprintf("failOpen=%t", failOpen), func(t *testing.T) {
			cfg := decoder.Configuration{SplitTrg: true, FileOut: "first.h5", FileOut2: "second.h5"}
			reader := testReader(t, cfg, 0)
			first := &testOutput{closeErr: firstErr}
			second := &testOutput{closeErr: secondErr}
			err := processFile(reader, func(path string) (output, error) {
				if path == cfg.FileOut {
					return first, nil
				}
				if failOpen {
					return nil, openErr
				}
				return second, nil
			})
			if !errors.Is(err, firstErr) || !strings.Contains(err.Error(), cfg.FileOut2) || first.closes != 1 {
				t.Fatalf("first close count=%d, error=%v", first.closes, err)
			}
			if failOpen {
				if !errors.Is(err, openErr) || second.closes != 0 {
					t.Fatalf("second close count=%d, error=%v", second.closes, err)
				}
			} else if !errors.Is(err, secondErr) || second.closes != 1 {
				t.Fatalf("second close count=%d, error=%v", second.closes, err)
			}
		})
	}
}
