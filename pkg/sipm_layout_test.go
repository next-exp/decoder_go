package decoder

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMissingSiPMLinkIsNotSuppression(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true, ReadSiPMs: true})
	// A DATE event with one SiPM equipment header but no partner link.
	words := buildFW10Header()
	for i := 0; i+1 < len(words); i += 2 {
		words[i], words[i+1] = words[i+1], words[i]
	}
	var eq EquipmentHeaderStruct
	var ldc EventHeaderStruct
	eq.EquipmentSize = EquipmentSizeType(binary.Size(eq) + binary.Size(words))
	ldc.EventHeadSize = EventHeadSizeType(binary.Size(ldc))
	ldc.EventSize = EventSizeType(ldc.EventHeadSize) + EventSizeType(eq.EquipmentSize)
	var packet bytes.Buffer
	for _, part := range []any{ldc, eq, words} {
		if err := binary.Write(&packet, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}
	e, err := ReadGDC(packet.Bytes(), EventHeaderStruct{})
	if err == nil || !strings.Contains(err.Error(), "unpaired SiPM") || !e.Error {
		t.Fatalf("incomplete SiPM payload: flagged=%t err=%v", e.Error, err)
	}
}

// Decode the two interleaved links of one ZS FEB. A zero mask uses the
// empty FEB marker instead of a time slice with a channel mask.
func suppressedEvent(t *testing.T, id uint32, mask, adc, code uint16) *EventType {
	t.Helper()
	payload := []uint16{2, 0xffff, 0xffff}
	if mask != 0 {
		payload = []uint16{0, 0, 0, 0, 0, mask, adc << 4, 0xffff, 0xffff}
	}
	var links [2][]uint16
	for i, word := range payload {
		links[i%2] = append(links[i%2], word)
	}
	h := EventFormat{FWVersion: 10, TriggerType: code, NumberOfChannels: 1,
		ZeroSuppression: true, BufferSamples: 160, BufferSamples2: 240}
	e := newTestEvent()
	e.EventID, e.TriggerType = id, code
	pending := make(map[uint16][]uint16)
	for i, data := range links {
		h.FecID = uint16(2 + i)
		ReadSipmFEC(data, &h, &EventHeaderStruct{}, e, pending)
	}
	if e.Error || len(pending) != 0 {
		t.Fatal("failed to decode paired SiPM links")
	}
	return e
}

func TestNoDBSiPMZeroSuppression(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    uint16
		samples int
		masks   []uint16
	}{
		{"alternating channels", 1, 4, []uint16{1, 2, 0}},
		{"empty first", 9, 6, []uint16{0, 2, 1}},
		{"fully suppressed", 9, 6, []uint16{0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := []uint16{1001, 1000}
			setTestConfiguration(t, Configuration{NoDB: true, ReadSiPMs: true, WriteData: true, SipmElectronicsIDs: ids})
			path := filepath.Join(t.TempDir(), "zs.h5")
			w, err := NewWriter(path)
			if err != nil {
				t.Fatal(err)
			}
			ids[0] = 1002 // The writer must own the fixed order.
			want := make([]int16, len(tc.masks)*2*tc.samples)
			for i, mask := range tc.masks {
				adc := uint16(101 + i)
				e := suppressedEvent(t, uint32(i+1), mask, adc, tc.code)
				if err := w.WriteEvent(e); err != nil {
					t.Errorf("event %d: %v", i+1, err)
				}
				if mask != 0 {
					want[(2*i+int(mask-1))*tc.samples] = int16(adc)
				}
			}
			if err := w.WriteEvent(suppressedEvent(t, 4, 4, 104, tc.code)); err == nil || !strings.Contains(err.Error(), "unmapped electronics ID 1002") {
				t.Errorf("unexpected channel error: %v", err)
			}
			if err := w.WriteEvent(suppressedEvent(t, 5, 0, 0, 10-tc.code)); err == nil || !strings.Contains(err.Error(), "sipmrwf") {
				t.Errorf("unexpected sample count error: %v", err)
			}
			if err := w.WriteEvent(newTestEvent()); err == nil || !strings.Contains(err.Error(), "missing SiPM") {
				t.Errorf("missing header accepted: %v", err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f := openForRead(t, path)
			rows := readTableRows[SensorMappingHDF5](t, f, "/Sensors/DataSiPM")
			if !slices.Equal(rows, []SensorMappingHDF5{{1000, -1}, {1001, -1}}) {
				t.Errorf("unexpected sensor rows %+v", rows)
			}
			got, dims := readInt16Dataset(t, f, "/RD/sipmrwf")
			if !slices.Equal(dims, []uint{3, 2, uint(tc.samples)}) || !slices.Equal(got, want) {
				t.Errorf("shape %v samples %v, want %v", dims, got, want)
			}
			if n := datasetDims(t, f, "/Run/events")[0]; n != 3 {
				t.Errorf("event count %d", n)
			}
		})
	}
}

func TestResolveSipmElectronicsIDs(t *testing.T) {
	for _, invalid := range [][]uint16{{999}, {1064}, {57000}, {1000, 1000}} {
		if _, err := ResolveSipmElectronicsIDs(invalid); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	omitted, err := ResolveSipmElectronicsIDs(nil)
	if err != nil || omitted != nil {
		t.Errorf("omitted: %#v %v", omitted, err)
	}
	empty, err := ResolveSipmElectronicsIDs([]uint16{})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("explicit none: %#v %v", empty, err)
	}
}

func TestStandaloneNoDBRejectsOnlySuppressedSiPMWrites(t *testing.T) {
	// Even a complete run mapping says nothing about a test setup.
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	mapping := make(map[uint16]uint16)
	for id := uint16(1000); id < 1064; id++ {
		mapping[id] = id
	}
	sensorsMap = SensorsMap{Sipms: SensorMapping{ToSensorID: mapping}}
	setTestConfiguration(t, Configuration{NoDB: true, ReadSiPMs: true, WriteData: true})
	path := filepath.Join(t.TempDir(), "standalone.h5")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(event *EventType) {
		t.Helper()
		if err := w.WriteEvent(event); err == nil || !strings.Contains(err.Error(), "zero-suppressed SiPM data") {
			t.Errorf("expected a missing layout error, got %v", err)
		}
	}
	reject(suppressedEvent(t, 1, 0, 0, 1))
	reject(suppressedEvent(t, 2, 1, 10, 1))
	for _, n := range []uint32{3, 4} {
		e := newTestEvent()
		e.EventID = n
		e.SipmWaveforms = map[uint16][]int16{13036: {int16(n), 12, 14, 16}}
		if err := w.WriteEvent(e); err != nil {
			t.Errorf("unsuppressed event %d: %v", n, err)
		}
	}
	reject(suppressedEvent(t, 5, 0, 0, 1))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := openForRead(t, path)
	rows := readTableRows[SensorMappingHDF5](t, f, "/Sensors/DataSiPM")
	if !slices.Equal(rows, []SensorMappingHDF5{{13036, -1}}) {
		t.Errorf("unexpected sensor rows %+v", rows)
	}
	got, dims := readInt16Dataset(t, f, "/RD/sipmrwf")
	if !slices.Equal(dims, []uint{2, 1, 4}) || !slices.Equal(got, []int16{3, 12, 14, 16, 4, 12, 14, 16}) || datasetDims(t, f, "/Run/events")[0] != 2 {
		t.Errorf("SiPM output shape %v or data incorrect: %v", dims, got)
	}
}
