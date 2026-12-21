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
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	sensorsMap = SensorsMap{}
	for _, invalid := range [][]uint16{nil, {999}, {1064}, {57000}, {1000, 1000}} {
		if _, err := ResolveSipmElectronicsIDs(invalid); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	empty, err := ResolveSipmElectronicsIDs([]uint16{})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("explicit none: %#v %v", empty, err)
	}
	mapping := map[uint16]uint16{1000: 0}
	sensorsMap.Sipms.ToSensorID = mapping
	if _, err := ResolveSipmElectronicsIDs(nil); err == nil {
		t.Fatal("accepted incomplete FEB")
	}
	for i := uint16(0); i < 64; i++ {
		mapping[1000+i] = 63 - i
		mapping[56000+i] = 127 - i
	}
	got, err := ResolveSipmElectronicsIDs(nil)
	if err != nil || len(got) != 128 || got[0] != 1000 || got[63] != 1063 || got[64] != 56000 || got[127] != 56063 {
		t.Fatalf("sparse FEB IDs: %v %v", got, err)
	}
	mapping[1000] = 0
	if _, err := ResolveSipmElectronicsIDs(nil); err == nil {
		t.Fatal("accepted duplicate sensor")
	}
}

func TestNoDBZSMappingFallback(t *testing.T) {
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	sensorsMap = SensorsMap{}
	setTestConfiguration(t, Configuration{NoDB: true, ReadSiPMs: true, WriteData: true})
	path := filepath.Join(t.TempDir(), "fallback.h5")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteEvent(suppressedEvent(t, 1, 1, 100, 1)); err == nil {
		t.Error("allowed first ZS hit to determine output layout")
	}
	sensorsMap.Sipms.ToSensorID = map[uint16]uint16{}
	for i := uint16(0); i < 64; i++ {
		sensorsMap.Sipms.ToSensorID[1000+i] = 63 - i
	}
	if err := w.WriteEvent(suppressedEvent(t, 2, 0, 0, 1)); err != nil {
		t.Error(err)
	}
	if err := w.WriteEvent(suppressedEvent(t, 3, 2, 88, 1)); err != nil {
		t.Error(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := openForRead(t, path)
	got, dims := readInt16Dataset(t, f, "/RD/sipmrwf")
	if !slices.Equal(dims, []uint{2, 64, 4}) || got[64*4+4] != 88 {
		t.Errorf("SiPM output shape %v or data incorrect", dims)
	}
}
