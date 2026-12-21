package decoder

import (
	"fmt"
	"slices"
)

const (
	maxSipmFEBs    = 56
	channelsPerFEB = 64
)

// ResolveSipmElectronicsIDs validates an explicit readout. Keep nil (infer
// from unsuppressed packets) distinct from an explicit empty selection.
func ResolveSipmElectronicsIDs(ids []uint16) ([]uint16, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for i, id := range ids {
		base := id / 1000
		if base == 0 || base > maxSipmFEBs || id%1000 >= channelsPerFEB {
			return nil, fmt.Errorf("invalid SiPM electronics ID %d", id)
		}
		if i > 0 && id == ids[i-1] {
			return nil, fmt.Errorf("duplicate SiPM electronics ID %d", id)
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
