package decoder

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDBWriterRejectsUnmappedWaveforms(t *testing.T) {
	setTestConfiguration(t, Configuration{WriteData: true})
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	sensorsMap = SensorsMap{
		Pmts:  SensorMapping{ToSensorID: map[uint16]uint16{100: 0}},
		Sipms: SensorMapping{ToSensorID: map[uint16]uint16{1000: 5000}},
	}
	makeEvent := func(id uint32) *EventType {
		e := newTestEvent()
		e.EventID, e.TriggerType = id, 9
		e.PmtWaveforms[100] = []int16{10, 12}
		e.BlrWaveforms[100] = []int16{20, 22}
		e.SipmWaveforms[1000] = []int16{30, 32}
		return e
	}
	for _, tc := range []struct {
		dataset string
		badID   uint16
		change  func(*EventType)
	}{
		{"pmtrwf", 101, func(e *EventType) {
			delete(e.PmtWaveforms, 100)
			e.PmtWaveforms[101] = []int16{11, 12}
		}},
		{"pmtblr", 102, func(e *EventType) {
			e.BlrWaveforms[102] = []int16{21, 22}
		}},
		{"sipmrwf", 1001, func(e *EventType) {
			delete(e.SipmWaveforms, 1000)
			e.SipmWaveforms[1001] = []int16{31, 32}
		}},
	} {
		t.Run(tc.dataset, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mapped.h5")
			w, err := NewWriter(path)
			if err != nil {
				t.Fatal(err)
			}
			// Reject bad IDs both before layout creation and on later appends.
			for _, id := range []uint32{1, 2, 3} {
				e := makeEvent(id)
				if id != 2 {
					tc.change(e)
				}
				err := w.WriteEvent(e)
				if id == 2 {
					if err != nil {
						t.Error(err)
					}
					continue
				}
				want := fmt.Sprintf("event %d code 9: %s: unmapped electronics ID %d", id, tc.dataset, tc.badID)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("got %v, want %q", err, want)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f := openForRead(t, path)
			rows := readTableRows[EventDataHDF5](t, f, "/Run/events")
			if len(rows) != 1 || rows[0].evt_number != 2 {
				t.Errorf("unexpected event metadata: %+v", rows)
			}
			for _, name := range []string{"/Trigger/trigger", "/Trigger/events", "/RD/pmt_baselines", "/RD/blr_baselines"} {
				if dims := datasetDims(t, f, name); dims[0] != 1 {
					t.Errorf("%s shape %v", name, dims)
				}
			}
			for name, want := range map[string][]int16{"pmtrwf": {10, 12}, "pmtblr": {20, 22}, "sipmrwf": {30, 32}} {
				got, dims := readInt16Dataset(t, f, "/RD/"+name)
				if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(dims, []uint{1, 1, 2}) {
					t.Errorf("%s shape %v data %v, want one row %v", name, dims, got, want)
				}
			}
		})
	}
}

func TestDBWriterKeepsDedicatedInputsAndSparseRows(t *testing.T) {
	cfg := Configuration{WriteData: true, ExtTrigger: 115, PmtSumCh: 116}
	setTestConfiguration(t, cfg)
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	sensorsMap = SensorsMap{
		Pmts:  SensorMapping{ToSensorID: map[uint16]uint16{100: 0, 102: 1}},
		Sipms: SensorMapping{ToSensorID: map[uint16]uint16{1000: 5000, 1001: 5001}},
	}
	e := newTestEvent()
	e.PmtConfig.DualMode = true
	e.PmtWaveforms[100] = []int16{10, 12}
	e.PmtWaveforms[112] = []int16{20, 22}
	e.PmtWaveforms[115] = []int16{30, 32}
	e.PmtWaveforms[116] = []int16{40, 42}
	e.Baselines[116] = 123
	e.SipmWaveforms[1001] = []int16{50, 52}
	// Fiber output includes a row even if the sensor ID is unknown.
	e.FibersLG[500] = []int16{60, 62}
	processPmtIds(e, cfg)
	path := filepath.Join(t.TempDir(), "special.h5")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteEvent(e); err != nil {
		t.Error(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := openForRead(t, path)
	fibers := readTableRows[SensorMappingHDF5](t, f, "/Sensors/DataFiberLG")
	if !reflect.DeepEqual(fibers, []SensorMappingHDF5{{500, 0xFFFF}}) {
		t.Errorf("unexpected fiber mapping: %v", fibers)
	}
	for name, want := range map[string][]int16{
		"pmtrwf": {10, 12, 0, 0}, "pmtblr": {20, 22, 0, 0}, "sipmrwf": {0, 0, 50, 52},
		"fiberrwf_lg": {60, 62},
		"ext_pmt":     {30, 32}, "pmt_sum": {40, 42}, "pmt_sum_baseline": {123},
	} {
		got, _ := readInt16Dataset(t, f, "/RD/"+name)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s data %v, want %v", name, got, want)
		}
	}
}
