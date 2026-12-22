package decoder

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMixedTriggerGeometry(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true, WriteData: true})
	for name, codes := range map[string][]uint16{
		"16271":      {1, 9, 1, 1, 9, 9, 9, 9},
		"long first": {9, 1, 9},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mixed.h5")
			w, err := NewWriter(path)
			if err != nil {
				t.Fatal(err)
			}
			var wantPMT, wantSiPM []int16
			var wantIDs []int32
			for i, code := range codes {
				n := 80
				if code == 9 {
					n = 160
				}
				e := newTestEvent()
				e.EventID = uint32(i + 1)
				e.TriggerType = code
				e.PmtWaveforms[100] = rampWaveform(1000*i, n)
				e.SipmWaveforms[1001] = rampWaveform(1000*i, n/40)
				err := w.WriteEvent(e)
				if code != codes[0] {
					if err == nil || !strings.Contains(err.Error(), "pmtrwf") {
						t.Fatalf("expected incompatible waveform error, got %v", err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				wantIDs = append(wantIDs, int32(i+1))
				wantPMT = append(wantPMT, e.PmtWaveforms[100]...)
				wantSiPM = append(wantSiPM, e.SipmWaveforms[1001]...)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f := openForRead(t, path)
			events := readTableRows[EventDataHDF5](t, f, "/Run/events")
			triggers := readTableRows[TriggerTypeHDF5](t, f, "/Trigger/trigger")
			if len(events) != len(wantIDs) || len(triggers) != len(wantIDs) {
				t.Fatalf("metadata rows %d/%d want %d", len(events), len(triggers), len(wantIDs))
			}
			for i, id := range wantIDs {
				if events[i].evt_number != id || triggers[i].trigger_type != int32(codes[0]) {
					t.Fatalf("wrong metadata at row %d", i)
				}
			}
			for key, want := range map[string][]int16{"pmtrwf": wantPMT, "sipmrwf": wantSiPM} {
				samples, dims := readInt16Dataset(t, f, "/RD/"+key)
				if !reflect.DeepEqual(samples, want) || dims[0] != uint(len(wantIDs)) {
					t.Errorf("%s contents or shape changed: %v", key, dims)
				}
			}
		})
	}
}

func TestWaveformLayoutValidation(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true})
	var first eventLayout
	if err := first.measure(buildWriterTestEvent(1, 0), nil); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*EventType){
		"ragged PMT": func(e *EventType) { e.PmtWaveforms[102] = make([]int16, 12) },
		"SiPM":       func(e *EventType) { delete(e.SipmWaveforms, 1000) },
		"fiber gain": func(e *EventType) { e.FibersLG[500] = make([]int16, 16) },
		"BLR":        func(e *EventType) { e.BlrWaveforms = nil },
		"sum":        func(e *EventType) { e.PmtSumWaveform = nil },
		"external":   func(e *EventType) { *e.ExtTrgWaveform = make([]int16, 18) },
		"identity":   func(e *EventType) { e.FibersHG[502] = e.FibersHG[500]; delete(e.FibersHG, 500) },
	} {
		e := buildWriterTestEvent(2, 0)
		change(e)
		var next eventLayout
		if next.measure(e, &first) == nil && first.check(&next) == nil {
			t.Errorf("%s change went undetected", name)
		}
	}
}

func TestFullySuppressedSiPMsKeepHeaderLength(t *testing.T) {
	setTestConfiguration(t, Configuration{})
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	sensorsMap = SensorsMap{Sipms: SensorMapping{ToSensorID: map[uint16]uint16{1000: 5001}}}
	e := newTestEvent()
	e.sipmSamples = 40
	var first, second eventLayout
	if err := first.measure(e, nil); err != nil {
		t.Fatal(err)
	}
	e.SipmWaveforms[1000] = make([]int16, 40)
	if err := second.measure(e, &first); err != nil {
		t.Fatal(err)
	}
	if err := first.check(&second); err != nil {
		t.Fatal(err)
	}
	e.sipmSamples = 80
	e.SipmWaveforms = nil
	if err := second.measure(e, &first); err != nil {
		t.Fatal(err)
	}
	if first.check(&second) == nil {
		t.Fatal("missed a change in suppressed SiPM geometry")
	}
}

func TestHDF5WriteFailure(t *testing.T) {
	cfg := Configuration{NoDB: true, WriteData: true, SplitTrg: true, TrgCode2: 3}
	setTestConfiguration(t, cfg)
	w, err := NewWriter(filepath.Join(t.TempDir(), "failed.h5"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	write := func(e *EventType) error { return ProcessDecodedEvent(*e, cfg, nil, w) }
	bad := buildWriterTestEvent(0, 0)
	bad.PmtWaveforms[100] = nil
	var rejected *EventValidationError
	if err := write(bad); !errors.As(err, &rejected) || w.EvtCounter != 0 {
		t.Fatalf("expected pre-append validation failure, got %v", err)
	}
	if err = write(buildWriterTestEvent(1, 0)); err != nil {
		t.Fatal(err)
	}
	// Simulate losing a dataset after file creation.
	ds := w.SipmWaveforms
	w.SipmWaveforms = nil
	err = write(buildWriterTestEvent(2, 100))
	w.SipmWaveforms = ds
	if err == nil || errors.As(err, &rejected) || !strings.Contains(err.Error(), "sipmrwf") {
		t.Fatalf("missing write failure: %v", err)
	}
	if got := write(buildWriterTestEvent(3, 200)); got != err || w.EvtCounter != 1 {
		t.Fatalf("partial file accepted subsequent data, count=%d, error=%v", w.EvtCounter, got)
	}
}
