package decoder

import "fmt"

const (
	triggerLinks = 4
	slotsPerLink = 12
	N_TRG_CH     = triggerLinks * slotsPerLink
)

// The writer fixes both the output order and the gain selection for a file.
// PMTs and fibers share a trigger array, but have different input numbering.
type triggerLayout struct {
	links        [triggerLinks]TriggerLinkConfig
	hasSum       bool
	width        int
	pmts, fibers map[uint16]int // electronics ID -> /Trigger/events column
}

func (l *triggerLayout) configure(cfg Configuration) error {
	for link := range cfg.BFTriggers {
		if _, ok := cfg.TriggerLinks[link]; ok {
			return fmt.Errorf("trigger link %d specified in both trigger_links and bf_triggers", link)
		}
	}
	if err := l.setLinks(cfg.BFTriggers); err != nil {
		return err
	}
	return l.setLinks(cfg.TriggerLinks)
}

func (l *triggerLayout) setLinks(settings map[uint16]TriggerLinkConfig) error {
	for link, cfg := range settings {
		if link >= triggerLinks {
			return fmt.Errorf("invalid trigger link %d (expected 0..3)", link)
		}
		if cfg.HighGainMask >= 1<<slotsPerLink {
			return fmt.Errorf("trigger link %d: high_gain_mask %#x exceeds 12 bits", link, cfg.HighGainMask)
		}
		l.links[link] = cfg
		l.hasSum = l.hasSum || cfg.Sum
	}
	return nil
}

// Index the same fixed columns for every event, including absent waveforms
// with a DB mapping. The trigger FEC can precede the waveform FECs.
func (l *triggerLayout) index(e *EventType) {
	l.pmts = make(map[uint16]int)
	l.fibers = make(map[uint16]int)
	if configuration.NoDB {
		ids := buildSortedElecIDs(e.PmtWaveforms, e.FibersLG)
		l.width = len(ids)
		for col, id := range ids {
			if _, ok := e.PmtWaveforms[id]; ok {
				l.pmts[id] = col
			} else {
				l.fibers[id] = col
			}
		}
		return
	}
	pmts, fibers := sensorsMap.Pmts.ToSensorID, sensorsMap.Fibers.ToSensorID
	ids := buildSortedSensorIDs(pmts, fibers)
	l.width = len(ids)
	cols := make(map[uint16]int, len(ids))
	for col, id := range ids {
		cols[id] = col
	}
	for wire, sensor := range pmts {
		l.pmts[wire] = cols[sensor]
	}
	for wire, sensor := range fibers {
		l.fibers[wire] = cols[sensor]
	}
}

func (l *triggerLayout) resolve(channels []uint16) ([]int16, []int16) {
	hits := make([]int16, l.width)
	var sums []int16
	if l.hasSum {
		sums = make([]int16, triggerLinks)
	}
	for _, ch := range channels {
		group, slot := ch/100, ch%100
		// SUM replaces the trigger source even if the physical PMT is
		// mapped or the board does not transmit a SUM waveform.
		if group >= 1 && group <= triggerLinks && slot == 11 && l.links[group-1].Sum {
			sums[group-1] = 1
			continue
		}
		if col, ok := l.pmts[ch]; ok {
			hits[col] = 1
			continue
		}
		var id uint16
		if group >= 1 && group <= triggerLinks && slot < slotsPerLink {
			cfg := l.links[group-1]
			// The BF FPGA selects one of two ADC inputs before reporting
			// the slot. Adjacent slots always have distinct input pairs.
			id = 100*group + 2*slot
			if CheckBit(cfg.HighGainMask, slot) {
				id++
			}
		} else {
			// Callers can also supply explicit wire IDs outside the
			// 48-slot FEC encoding (e.g. HG wire 501 for LG row 500).
			id = ch
		}
		// Unpaired readouts retain the actual ADC wire as a row.
		// Dual-gain readouts use the same LG row as processFiberIds.
		if _, separate := l.fibers[id]; !separate && id%2 == 1 {
			id = fiberLGPartner(id)
		}
		if col, ok := l.fibers[id]; ok {
			hits[col] = 1
		} else {
			fmt.Println("Trigger channel not found: ", ch)
		}
	}
	return hits, sums
}
