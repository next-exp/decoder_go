package decoder

import (
	"fmt"
	"slices"
)

// Each writer has its own layout. The file's channel tables apply to every
// event, so a change of identity is as significant as a change of row count.
type waveformLayout struct {
	name    string
	order   []SensorMappingHDF5
	mapped  map[uint16]struct{} // Only needed for fixed rows.
	samples int
}

type eventLayout struct {
	pmt, blr, sipm, lg, hg waveformLayout
	external, sum          int
}

// Index the actual output rows once per writer. A missing input may be
// zero-suppressed, but every supplied waveform must have a destination.
func mappedChannels(order []SensorMappingHDF5) map[uint16]struct{} {
	ids := make(map[uint16]struct{}, len(order))
	for _, row := range order {
		ids[uint16(row.channel)] = struct{}{}
	}
	return ids
}

func (l *waveformLayout) measure(name string, order []SensorMappingHDF5, waves map[uint16][]int16, samples int) error {
	l.name, l.order, l.samples = name, order, samples
	for ch, values := range waves {
		if l.mapped != nil {
			if _, ok := l.mapped[ch]; !ok {
				return fmt.Errorf("%s: unmapped electronics ID %d", name, ch)
			}
		}
		if len(values) == 0 {
			return fmt.Errorf("%s channel %d has no samples", name, ch)
		}
		if l.samples == 0 {
			l.samples = len(values)
		}
		if len(values) != l.samples {
			return fmt.Errorf("%s channel %d: expected %d samples, got %d", name, ch, l.samples, len(values))
		}
	}
	if len(order) == 0 {
		if len(waves) > 0 {
			return fmt.Errorf("%s has waveforms but no sensor mapping", name)
		}
		l.samples = 0
	} else if l.samples == 0 {
		// Preserve the single zero placeholder used for disabled mapped detectors.
		l.samples = 1
	}
	return nil
}

func (l *eventLayout) measure(e *EventType, previous *eventLayout) error {
	var pmts, blrs, sipms, lg, hg []SensorMappingHDF5
	if configuration.NoDB {
		pmts = sortSensorsByElecID(e.PmtWaveforms)
		blrs = sortSensorsByElecID(e.BlrWaveforms)
		// Unsuppressed packets describe the complete readout. A ZS packet
		// only describes hits, even if its IDs match a previous event.
		if e.sipmZS && l.sipm.mapped == nil {
			return fmt.Errorf("sipmrwf: cannot write zero-suppressed SiPM data in no_db without an explicit FEB layout")
		}
		if l.sipm.mapped != nil {
			sipms = l.sipm.order
			if len(sipms) != 0 && e.sipmSamples == 0 && len(e.SipmWaveforms) == 0 {
				return fmt.Errorf("sipmrwf: missing SiPM data and header")
			}
		} else {
			sipms = sortSensorsByElecID(e.SipmWaveforms)
		}
		lg = sortSensorsByElecID(e.FibersLG)
		hg = sortSensorsByElecID(e.FibersHG)
	} else {
		// The DB mapping is fixed for the writer's lifetime. Reuse its
		// order instead of sorting thousands of SiPMs on every event.
		if previous == nil {
			pmts = sortSensorsBySensorID(sensorsMap.Pmts.ToSensorID)
			sipms = sortSensorsBySensorID(sensorsMap.Sipms.ToSensorID)
			l.pmt.mapped = mappedChannels(pmts)
			l.sipm.mapped = mappedChannels(sipms)
		} else {
			pmts, sipms = previous.pmt.order, previous.sipm.order
			l.pmt.mapped, l.sipm.mapped = previous.pmt.mapped, previous.sipm.mapped
		}
		if len(e.BlrWaveforms) > 0 {
			blrs = pmts
			l.blr.mapped = l.pmt.mapped
		}
		// Fiber rows are built from the incoming IDs, including an explicit
		// 0xFFFF sensor ID for unknown fibers. check locks that order thereafter.
		lg = sortSensorsBySensorIDForWaveforms(sensorsMap.Fibers.ToSensorID, e.FibersLG)
		hg = sortSensorsBySensorIDForWaveforms(sensorsMap.Fibers.ToSensorID, e.FibersHG)
	}
	if err := l.pmt.measure("pmtrwf", pmts, e.PmtWaveforms, 0); err != nil {
		return err
	}
	if err := l.blr.measure("pmtblr", blrs, e.BlrWaveforms, l.pmt.samples); err != nil {
		return err
	}
	if err := l.sipm.measure("sipmrwf", sipms, e.SipmWaveforms, e.sipmSamples); err != nil {
		return err
	}
	if err := l.lg.measure("fiberrwf_lg", lg, e.FibersLG, 0); err != nil {
		return err
	}
	if err := l.hg.measure("fiberrwf_hg", hg, e.FibersHG, l.lg.samples); err != nil {
		return err
	}
	if e.ExtTrgWaveform != nil {
		l.external = len(*e.ExtTrgWaveform)
		if l.external == 0 {
			return fmt.Errorf("empty ext_pmt waveform")
		}
	}
	if e.PmtSumWaveform != nil {
		l.sum = len(*e.PmtSumWaveform)
		if l.sum == 0 {
			return fmt.Errorf("empty pmt_sum waveform")
		}
	}
	return nil
}

func (l *eventLayout) check(next *eventLayout) error {
	for _, pair := range [][2]*waveformLayout{{&l.pmt, &next.pmt}, {&l.blr, &next.blr}, {&l.sipm, &next.sipm}, {&l.lg, &next.lg}, {&l.hg, &next.hg}} {
		a, b := pair[0], pair[1]
		if len(a.order) != len(b.order) || a.samples != b.samples {
			return fmt.Errorf("%s: expected %d channels × %d samples, got %d × %d", a.name, len(a.order), a.samples, len(b.order), b.samples)
		}
		if !slices.Equal(a.order, b.order) {
			return fmt.Errorf("%s: sensor order changed", a.name)
		}
	}
	if l.external != next.external {
		return fmt.Errorf("ext_pmt: expected %d samples, got %d", l.external, next.external)
	}
	if l.sum != next.sum {
		return fmt.Errorf("pmt_sum: expected %d samples, got %d", l.sum, next.sum)
	}
	return nil
}
