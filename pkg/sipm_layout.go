package decoder

import (
	"fmt"
	"slices"
)

const (
	maxSipmFEBs    = 56
	channelsPerFEB = 64
)

// ResolveSipmElectronicsIDs returns a private, sorted copy of the active
// channels. An explicit empty list disables SiPM output. Only an omitted
// layout uses the run mapping, which must cover every channel of each FEB.
func ResolveSipmElectronicsIDs(ids []uint16) ([]uint16, error) {
	fromDB := ids == nil
	if fromDB {
		mapping := sensorsMap.Sipms.ToSensorID
		if len(mapping) == 0 {
			return nil, fmt.Errorf("no SiPM readout layout or run mapping for no_db")
		}
		ids = make([]uint16, 0, len(mapping))
		seen := make(map[uint16]bool, len(mapping))
		for id, sensor := range mapping {
			if seen[sensor] {
				return nil, fmt.Errorf("duplicate SiPM sensor ID %d in run mapping", sensor)
			}
			seen[sensor] = true
			ids = append(ids, id)
		}
	} else {
		ids = slices.Clone(ids)
	}
	slices.Sort(ids)
	var counts [maxSipmFEBs]int
	for i, id := range ids {
		base := id / 1000
		if base == 0 || base > maxSipmFEBs || id%1000 >= channelsPerFEB {
			return nil, fmt.Errorf("invalid SiPM electronics ID %d", id)
		}
		if i > 0 && id == ids[i-1] {
			return nil, fmt.Errorf("duplicate SiPM electronics ID %d", id)
		}
		counts[base-1]++
	}
	if fromDB {
		for feb, count := range counts {
			if count != 0 && count != channelsPerFEB {
				return nil, fmt.Errorf("incomplete SiPM mapping for FEB %d: %d of %d channels", feb, count, channelsPerFEB)
			}
		}
	}
	return ids, nil
}

func sipmLayout(ids []uint16) (waveformLayout, error) {
	ids, err := ResolveSipmElectronicsIDs(ids)
	if err != nil {
		return waveformLayout{}, err
	}
	rows := make([]SensorMappingHDF5, len(ids))
	for i, id := range ids {
		rows[i] = SensorMappingHDF5{channel: int32(id), sensorID: -1}
	}
	return waveformLayout{order: rows, mapped: mappedChannels(rows)}, nil
}
