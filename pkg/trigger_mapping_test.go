package decoder

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeTriggerMasks(t *testing.T, e *EventType, masks []uint64, width int) ([]int16, []int16) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "triggers.h5")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, mask := range masks {
		words := make([]uint16, 17)
		words[10], words[11], words[12] = uint16(mask>>32), uint16(mask>>16), uint16(mask)
		ReadTriggerFEC(words, e)
		e.EventID = uint32(i + 1)
		if err := w.WriteEvent(e); err != nil {
			w.Close()
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := openForRead(t, path)
	read := func(name string, cols int) []int16 {
		values, dims := readInt16Dataset(t, f, "/Trigger/"+name)
		if !slices.Equal(dims, []uint{uint(len(masks)), uint(cols)}) {
			t.Fatalf("%s shape %v", name, dims)
		}
		return values
	}
	hits := read("events", width)
	var sums []int16
	if f.LinkExists("/Trigger/sum") {
		sums = read("sum", 4)
		if !slices.Equal(sums, read("bf_sum", 4)) {
			t.Fatal("legacy SUM path differs from /Trigger/sum")
		}
	} else if f.LinkExists("/Trigger/bf_sum") {
		t.Fatal("legacy SUM path without /Trigger/sum")
	}
	return hits, sums
}

// Every link can be a PMT or BF board. In electronics order the expected
// result is an identity matrix. Reverse sensor order to exercise DB lookup.
func TestTriggerBoardCombinations(t *testing.T) {
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	masks := make([]uint64, 48)
	for i := range masks {
		masks[i] = 1 << i
	}
	masks = append(masks, 1<<48-1, 1<<11|1<<12|1<<15|1<<16|1<<31|1<<32|1<<35|1<<36, 0)
	for boards := 0; boards < 16; boards++ {
		e := newTestEvent()
		pmts, fibers := map[uint16]uint16{}, map[uint16]uint16{}
		for bit := 0; bit < 48; bit++ {
			link, slot := bit/12, bit%12
			base := 100 * (link + 1)
			if boards&(1<<link) != 0 {
				id := uint16(base + 2*slot)
				e.FibersLG[id] = []int16{1}
				e.FibersLG[id+1] = []int16{2}
				fibers[id] = uint16(47 - bit)
			} else {
				id := uint16(base + slot)
				e.PmtWaveforms[id] = []int16{3}
				pmts[id] = uint16(47 - bit)
			}
		}
		e.FiberConfig.ChannelsHG = true
		processFiberIds(e, Configuration{})
		sensorsMap = SensorsMap{Pmts: SensorMapping{ToSensorID: pmts}, Fibers: SensorMapping{ToSensorID: fibers}}
		for _, noDB := range []bool{true, false} {
			t.Run(fmt.Sprintf("bf_%04b/no_db_%t", boards, noDB), func(t *testing.T) {
				setTestConfiguration(t, Configuration{NoDB: noDB, WriteData: true})
				got, sums := writeTriggerMasks(t, e, masks, 48)
				if sums != nil {
					t.Fatal("unexpected SUM dataset")
				}
				for i, mask := range masks {
					for bit := 0; bit < 48; bit++ {
						col := bit
						if !noDB {
							col = 47 - bit
						}
						if v := got[48*i+col]; v != int16(mask>>bit&1) {
							t.Fatalf("mask %#x column %d = %d, expected bit %d", mask, col, v, bit)
						}
					}
				}
			})
		}
	}
}

// Use the real run 616 mapping but inject trigger masks. Both captured
// events have empty masks. LG and HG waveforms share one fiber row.
func TestHDDemoTriggerPositions(t *testing.T) {
	fixture := loadDBFixture(t, hddemoDBFixture)
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	pmts, fibers := map[uint16]uint16{}, map[uint16]uint16{}
	e := newTestEvent()
	e.FiberConfig.ChannelsHG = true
	for _, row := range fixture.ChannelMapping {
		id, sensor := uint16(row.ElecID), uint16(row.SensorID)
		switch {
		case id >= 100 && id < 400:
			fibers[id] = sensor
			e.FibersLG[id] = []int16{1}
			e.FibersHG[id] = []int16{2}
		case id >= 400 && id < 412:
			pmts[id] = sensor
			e.PmtWaveforms[id] = []int16{3}
		}
	}
	if len(fibers) != 36 || len(pmts) != 7 {
		t.Fatal("unexpected run 616 layout")
	}
	sensorsMap = SensorsMap{Pmts: SensorMapping{ToSensorID: pmts}, Fibers: SensorMapping{ToSensorID: fibers}}
	for _, noDB := range []bool{true, false} {
		t.Run(fmt.Sprintf("no_db_%t", noDB), func(t *testing.T) {
			cfg := Configuration{NoDB: noDB, WriteData: true}
			setTestConfiguration(t, cfg)
			// DB puts the seven PMTs before the 36 fibers.
			check := func(masks, wants []uint64) []int16 {
				t.Helper()
				got, sums := writeTriggerMasks(t, e, masks, 43)
				for i, want := range wants {
					for bit := 0; bit < 43; bit++ {
						col := bit
						if !noDB {
							col = (bit + 7) % 43
						}
						if v := got[43*i+col]; v != int16(want>>bit&1) {
							t.Fatalf("mask %#x column %d = %d, expected hit mask %#x", masks[i], col, v, want)
						}
					}
				}
				return sums
			}
			masks := make([]uint64, 43)
			for i := range masks {
				masks[i] = 1 << i
			}
			masks = append(masks, 1<<36-1, 1<<43-1, 0)
			check(masks, masks)

			// BF1 selects HG on slots 8 and 9 (swapped), BF2 only on
			// slot 8. BF2 and BF3 use SUM instead of individual slot 11.
			const settings = `{"bf_triggers":{
                "0":{"high_gain_mask":768},
                "1":{"high_gain_mask":256,"sum":true},
                "2":{"sum":true}
            }}`
			if err := json.Unmarshal([]byte(settings), &cfg); err != nil {
				t.Fatal(err)
			}
			setTestConfiguration(t, cfg)
			sums := check(
				[]uint64{1 << 8, 1 << 9, 1<<20 | 1<<21, 1<<11 | 1<<23 | 1<<35 | 1<<37, 0},
				[]uint64{1 << 9, 1 << 8, 1 << 21, 1<<11 | 1<<37, 0},
			)
			want := make([]int16, 20)
			want[13], want[14] = 1, 1
			if !slices.Equal(sums, want) {
				t.Fatalf("BF SUM %v, want %v", sums, want)
			}
		})
	}
}

func TestSharedTriggerSum(t *testing.T) {
	old := sensorsMap
	t.Cleanup(func() { sensorsMap = old })
	// Link 0 has a PMT row for slot 11, link 1 has no such row, link 2
	// uses BF SUM, and link 3 still triggers on physical PMT 411.
	e := newTestEvent()
	e.PmtWaveforms[111] = []int16{1}
	e.PmtWaveforms[200] = []int16{2}
	e.FibersLG[322] = []int16{3}
	e.PmtWaveforms[411] = []int16{4}
	sensorsMap = SensorsMap{
		Pmts:   SensorMapping{ToSensorID: map[uint16]uint16{111: 0, 200: 1, 411: 3}},
		Fibers: SensorMapping{ToSensorID: map[uint16]uint16{322: 2}},
	}
	for _, noDB := range []bool{false, true} {
		t.Run(fmt.Sprintf("no_db_%t", noDB), func(t *testing.T) {
			cfg := Configuration{NoDB: noDB, WriteData: true}
			if err := json.Unmarshal([]byte(`{
				"trigger_links":{"0":{"sum":true},"1":{"sum":true}},
				"bf_triggers":{"2":{"sum":true}}
			}`), &cfg); err != nil {
				t.Fatal(err)
			}
			setTestConfiguration(t, cfg)
			hits, sums := writeTriggerMasks(t, e, []uint64{
				1<<11 | 1<<23 | 1<<35 | 1<<47,
				1<<12 | 1<<23,
				0,
			}, 4)
			if want := []int16{0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0}; !slices.Equal(hits, want) {
				t.Fatalf("sensor hits %v, want %v", hits, want)
			}
			if want := []int16{1, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}; !slices.Equal(sums, want) {
				t.Fatalf("SUM hits %v, want %v", sums, want)
			}
		})
	}
}

func TestTriggerSumWithoutSensorRows(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true, WriteData: true,
		TriggerLinks: map[uint16]TriggerLinkConfig{3: {Sum: true}},
	})
	_, sums := writeTriggerMasks(t, newTestEvent(), []uint64{1 << 47}, 0)
	if !slices.Equal(sums, []int16{0, 0, 0, 1}) {
		t.Fatalf("SUM hits %v, want link 3", sums)
	}
}

func TestInvalidTriggerLinks(t *testing.T) {
	for _, cfg := range []Configuration{
		{BFTriggers: map[uint16]BFTriggerConfig{4: {Sum: true}}},
		{BFTriggers: map[uint16]BFTriggerConfig{0: {HighGainMask: 0x1000}}},
		{TriggerLinks: map[uint16]TriggerLinkConfig{4: {Sum: true}}},
		{TriggerLinks: map[uint16]TriggerLinkConfig{0: {HighGainMask: 0x1000}}},
		{TriggerLinks: map[uint16]TriggerLinkConfig{0: {Sum: true}}, BFTriggers: map[uint16]BFTriggerConfig{0: {}}},
	} {
		setTestConfiguration(t, cfg)
		path := filepath.Join(t.TempDir(), "invalid.h5")
		w, err := NewWriter(path)
		if err == nil {
			w.Close()
			t.Fatalf("accepted %v", cfg)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("writer touched output before validation")
		}
	}
}

func TestBFSeparateGainRows(t *testing.T) {
	setTestConfiguration(t, Configuration{NoDB: true, BFTriggers: map[uint16]BFTriggerConfig{0: {HighGainMask: 2}}})
	e := newTestEvent()
	for _, id := range []uint16{100, 101, 102, 103} {
		e.FibersLG[id] = []int16{1}
	}
	got, _ := writeTriggerMasks(t, e, []uint64{3}, 4)
	if !slices.Equal(got, []int16{1, 0, 0, 1}) {
		t.Fatalf("expected LG 100 and HG 103, got %v", got)
	}
}
