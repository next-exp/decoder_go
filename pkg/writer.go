package decoder

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"

	hdf5 "github.com/next-exp/hdf5-go"
)

type Writer struct {
	layout              eventLayout
	writeErr            error
	File                *hdf5.File
	Filename            string
	FirstEvt            bool
	RunGroup            *hdf5.Group
	RDGroup             *hdf5.Group
	SensorsGroup        *hdf5.Group
	TriggerGroup        *hdf5.Group
	EventTable          *hdf5.Dataset
	RunInfoTable        *hdf5.Dataset
	TriggerParamsTable  *hdf5.Dataset
	TriggerTypeTable    *hdf5.Dataset
	TriggerLostTable    *hdf5.Dataset
	TriggerChannels     *hdf5.Dataset
	PmtMappingTable     *hdf5.Dataset
	BlrMappingTable     *hdf5.Dataset
	SipmMappingTable    *hdf5.Dataset
	PmtWaveforms        *hdf5.Dataset
	BlrWaveforms        *hdf5.Dataset
	ExtTrgWaveform      *hdf5.Dataset
	PmtSumWaveform      *hdf5.Dataset
	PmtSumBaseline      *hdf5.Dataset
	SipmWaveforms       *hdf5.Dataset
	FiberWaveformsLG    *hdf5.Dataset
	FiberWaveformsHG    *hdf5.Dataset
	Baselines           *hdf5.Dataset
	BlrBaselines        *hdf5.Dataset
	FiberBaselinesLG    *hdf5.Dataset
	FiberBaselinesHG    *hdf5.Dataset
	FiberMappingTableLG *hdf5.Dataset
	FiberMappingTableHG *hdf5.Dataset
	EvtCounter          int
}

const N_TRG_CH = 48

var initStrings = sync.OnceFunc(func() { hdf5.SetStringLength(STRLEN) })
var initBlosc = sync.OnceValue(func() error {
	_, _, err := hdf5.RegisterBlosc()
	return err
})

func NewWriter(filename string) (*Writer, error) {
	initStrings()
	if configuration.UseBlosc {
		if err := initBlosc(); err != nil {
			return nil, fmt.Errorf("register Blosc: %w", err)
		}
	}

	var err error
	writer := &Writer{}
	if configuration.NoDB && configuration.SipmElectronicsIDs != nil {
		writer.layout.sipm, err = sipmLayout(configuration.SipmElectronicsIDs)
		if err != nil {
			return nil, err
		}
	}
	writer.File, err = openFile(filename)
	if err != nil {
		return nil, err
	}
	writer.Filename = filename

	errs := make([]error, 0)
	writer.RunGroup, err = createGroup(writer.File, "Run")
	if err != nil {
		errs = append(errs, err)
	}
	writer.RDGroup, err = createGroup(writer.File, "RD")
	if err != nil {
		errs = append(errs, err)
	}
	writer.SensorsGroup, err = createGroup(writer.File, "Sensors")
	if err != nil {
		errs = append(errs, err)
	}
	writer.TriggerGroup, err = createGroup(writer.File, "Trigger")
	if err != nil {
		errs = append(errs, err)
	}
	writer.EventTable, err = createTable(writer.RunGroup, "events", EventDataHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.RunInfoTable, err = createTable(writer.RunGroup, "runInfo", RunInfoHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.TriggerParamsTable, err = createTable(writer.TriggerGroup, "configuration", TriggerParamsHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.TriggerLostTable, err = createTable(writer.TriggerGroup, "triggerLost", TriggerLostHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.TriggerTypeTable, err = createTable(writer.TriggerGroup, "trigger", TriggerTypeHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.PmtMappingTable, err = createTable(writer.SensorsGroup, "DataPMT", SensorMappingHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.SipmMappingTable, err = createTable(writer.SensorsGroup, "DataSiPM", SensorMappingHDF5{})
	if err != nil {
		errs = append(errs, err)
	}
	writer.EvtCounter = 0
	if len(errs) > 0 {
		return nil, errors.Join(append(errs, writer.Close())...)
	}
	return writer, nil
}

func sortSensorsBySensorID(sensorsFromElecIDToSensorID map[uint16]uint16) []SensorMappingHDF5 {
	// The array MUST be allocated at creation, if not, HDF5 will panic
	// doing appends will not work
	sorted := make([]SensorMappingHDF5, len(sensorsFromElecIDToSensorID))
	count := 0
	for elecID, sensorID := range sensorsFromElecIDToSensorID {
		sensor := SensorMappingHDF5{
			channel:  int32(elecID),
			sensorID: int32(sensorID),
		}
		sorted[count] = sensor
		count++
	}

	// Sort by sensorID
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].sensorID == sorted[j].sensorID {
			return sorted[i].channel < sorted[j].channel
		}
		return sorted[i].sensorID < sorted[j].sensorID
	})
	return sorted
}

func sortSensorsBySensorIDForWaveforms(dbMap map[uint16]uint16, waveforms map[uint16][]int16) []SensorMappingHDF5 {
	// The array MUST be allocated at creation, if not, HDF5 will panic
	// doing appends will not work
	sorted := make([]SensorMappingHDF5, len(waveforms))
	count := 0
	for elecID := range waveforms {
		sensorID, exists := dbMap[elecID]
		if !exists {
			sensorID = uint16(0xFFFF)
		}
		sorted[count] = SensorMappingHDF5{
			channel:  int32(elecID),
			sensorID: int32(sensorID),
		}
		count++
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].sensorID == sorted[j].sensorID {
			return sorted[i].channel < sorted[j].channel
		}
		return sorted[i].sensorID < sorted[j].sensorID
	})
	return sorted
}

func sortSensorsByElecID(sensors map[uint16][]int16) []SensorMappingHDF5 {
	// The array MUST be allocated at creation, if not, HDF5 will panic
	// doing appends will not work
	nSensors := len(sensors)
	sorted := make([]SensorMappingHDF5, nSensors)
	count := 0
	for elecID, _ := range sensors {
		sensor := SensorMappingHDF5{
			channel:  int32(elecID),
			sensorID: -1,
		}
		sorted[count] = sensor
		count++
	}

	// Sort by sensorID
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].channel < sorted[j].channel
	})
	return sorted
}

func buildSortedElecIDs(pmtWaveforms map[uint16][]int16, fiberWaveforms map[uint16][]int16) []uint16 {
	all := make([]uint16, 0, len(pmtWaveforms)+len(fiberWaveforms))
	for elecID := range pmtWaveforms {
		all = append(all, elecID)
	}
	for elecID := range fiberWaveforms {
		all = append(all, elecID)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	return all
}

func buildSortedSensorIDs(pmtSensors map[uint16]uint16, fiberSensors map[uint16]uint16) []uint16 {
	all := make([]uint16, 0, len(pmtSensors)+len(fiberSensors))
	for _, sensorID := range pmtSensors {
		all = append(all, sensorID)
	}
	for _, sensorID := range fiberSensors {
		all = append(all, sensorID)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	return all
}

// WriteEvent validates geometry before appending any metadata. A failed
// HDF5 operation leaves the file incomplete and prevents further appends.
func (w *Writer) WriteEvent(event *EventType) error {
	if w.writeErr != nil {
		return w.writeErr
	}
	var next eventLayout
	// The channel list belongs to the writer. Each event supplies its own
	// sample count, even if its payload contains no active channels.
	next.sipm = w.layout.sipm
	var previous *eventLayout
	if w.FirstEvt {
		previous = &w.layout
	}
	if err := next.measure(event, previous); err != nil {
		return &EventValidationError{EventID: event.EventID, TriggerType: event.TriggerType, Err: err}
	}
	if w.FirstEvt {
		if err := w.layout.check(&next); err != nil {
			return &EventValidationError{EventID: event.EventID, TriggerType: event.TriggerType, Err: err}
		}
	} else {
		w.layout = next
	}
	if err := w.appendEvent(event); err != nil {
		w.writeErr = fmt.Errorf("file %s event %d code %d: %w", w.Filename, event.EventID, event.TriggerType, err)
		return w.writeErr
	}
	return nil
}

// A mapping and its optional baselines must always use the waveform order.
type waveformSet struct {
	layout                    waveformLayout
	waves                     map[uint16][]int16
	baselines                 map[uint16]uint16
	data, baseline, mapping   **hdf5.Dataset
	baselineName, mappingName string
}

func (w *Writer) createEventDatasets(event *EventType, sets []waveformSet) error {
	if err := writeEntryToTable(w.RunInfoTable, RunInfoHDF5{run_number: int32(event.RunNumber)}, 0); err != nil {
		return fmt.Errorf("write run info: %w", err)
	}
	if err := w.writeTriggerConfiguration(event.TriggerConfig); err != nil {
		return fmt.Errorf("write trigger configuration: %w", err)
	}
	l := &w.layout
	nTrgChs := len(l.pmt.order) + len(l.lg.order)
	if !configuration.NoDB {
		nTrgChs = len(sensorsMap.Pmts.ToSensorID) + len(sensorsMap.Fibers.ToSensorID)
	}
	var err error
	w.TriggerChannels, err = create2dArray(w.TriggerGroup, "events", nTrgChs)
	if err != nil {
		return fmt.Errorf("create trigger channels: %w", err)
	}
	for _, set := range sets {
		name, order := set.layout.name, set.layout.order
		if len(order) == 0 {
			continue
		}
		*set.data, err = create3dArray(w.RDGroup, name, len(order), set.layout.samples)
		if err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		if set.baseline != nil {
			*set.baseline, err = create2dArray(w.RDGroup, set.baselineName, len(order))
			if err != nil {
				return fmt.Errorf("create %s: %w", set.baselineName, err)
			}
		}
		if *set.mapping == nil {
			*set.mapping, err = createTable(w.SensorsGroup, set.mappingName, SensorMappingHDF5{})
			if err != nil {
				return err
			}
		}
		if err := writeArrayToTable(*set.mapping, &order, 0); err != nil {
			return fmt.Errorf("write %s: %w", set.mappingName, err)
		}
	}
	if l.external > 0 {
		w.ExtTrgWaveform, err = create2dArray(w.RDGroup, "ext_pmt", l.external)
		if err != nil {
			return fmt.Errorf("create ext_pmt: %w", err)
		}
	}
	if l.sum > 0 {
		w.PmtSumWaveform, err = create2dArray(w.RDGroup, "pmt_sum", l.sum)
		if err != nil {
			return fmt.Errorf("create pmt_sum: %w", err)
		}
		w.PmtSumBaseline, err = create2dArray(w.RDGroup, "pmt_sum_baseline", 1)
		if err != nil {
			return fmt.Errorf("create pmt_sum_baseline: %w", err)
		}
	}
	return nil
}

func (w *Writer) appendEvent(event *EventType) error {
	l := &w.layout
	sets := []waveformSet{
		{l.pmt, event.PmtWaveforms, event.Baselines, &w.PmtWaveforms, &w.Baselines, &w.PmtMappingTable, "pmt_baselines", "DataPMT"},
		{l.blr, event.BlrWaveforms, event.BlrBaselines, &w.BlrWaveforms, &w.BlrBaselines, &w.BlrMappingTable, "blr_baselines", "DataBLR"},
		{l.sipm, event.SipmWaveforms, nil, &w.SipmWaveforms, nil, &w.SipmMappingTable, "", "DataSiPM"},
		{l.lg, event.FibersLG, event.FiberBaselinesLG, &w.FiberWaveformsLG, &w.FiberBaselinesLG, &w.FiberMappingTableLG, "fiber_baselines_lg", "DataFiberLG"},
		{l.hg, event.FibersHG, event.FiberBaselinesHG, &w.FiberWaveformsHG, &w.FiberBaselinesHG, &w.FiberMappingTableHG, "fiber_baselines_hg", "DataFiberHG"},
	}
	if !w.FirstEvt {
		if err := w.createEventDatasets(event, sets); err != nil {
			return err
		}
		w.FirstEvt = true
	}
	for _, set := range sets {
		order := set.layout.order
		if len(order) == 0 {
			continue
		}
		if err := writeWaveforms(*set.data, set.waves, order, w.EvtCounter, len(order), set.layout.samples); err != nil {
			return fmt.Errorf("write %s: %w", set.layout.name, err)
		}
		if set.baseline != nil {
			if err := writeBaselines(*set.baseline, set.baselines, order, w.EvtCounter, len(order)); err != nil {
				return fmt.Errorf("write %s: %w", set.baselineName, err)
			}
		}
	}
	if event.ExtTrgWaveform != nil {
		if err := writeSingleWaveform(w.ExtTrgWaveform, event.ExtTrgWaveform, w.EvtCounter); err != nil {
			return fmt.Errorf("write ExtTrgWaveform: %w", err)
		}
	}
	if event.PmtSumWaveform != nil {
		if err := writeSingleWaveform(w.PmtSumWaveform, event.PmtSumWaveform, w.EvtCounter); err != nil {
			return fmt.Errorf("write PmtSumWaveform: %w", err)
		}
		pmtSumBaseline := []int16{int16(event.PmtSumBaseline)}

		if err := writeSingleWaveform(w.PmtSumBaseline, &pmtSumBaseline, w.EvtCounter); err != nil {
			return fmt.Errorf("write PmtSumBaseline: %w", err)
		}
	}

	if configuration.NoDB {
		sortedElecIDs := buildSortedElecIDs(event.PmtWaveforms, event.FibersLG)

		if err := writeTriggerChannelsNoDB(w.TriggerChannels, event.TriggerConfig.TrgChannels, sortedElecIDs, w.EvtCounter); err != nil {
			return fmt.Errorf("write TriggerChannels: %w", err)
		}
	} else {
		sortedSensorIDs := buildSortedSensorIDs(sensorsMap.Pmts.ToSensorID, sensorsMap.Fibers.ToSensorID)

		if err := writeTriggerChannels(w.TriggerChannels, event.TriggerConfig.TrgChannels, sensorsMap.Pmts.ToSensorID, sensorsMap.Fibers.ToSensorID, sortedSensorIDs, w.EvtCounter); err != nil {
			return fmt.Errorf("write TriggerChannels: %w", err)
		}
	}

	lost := TriggerLostHDF5{triggerLost1: int32(event.TriggerConfig.TriggerLost1), triggerLost2: int32(event.TriggerConfig.TriggerLost2)}
	if err := writeEntryToTable(w.TriggerLostTable, lost, w.EvtCounter); err != nil {
		return fmt.Errorf("write trigger losses: %w", err)
	}
	if err := writeEntryToTable(w.TriggerTypeTable, TriggerTypeHDF5{trigger_type: int32(event.TriggerType)}, w.EvtCounter); err != nil {
		return fmt.Errorf("write trigger type: %w", err)
	}
	stamp := EventDataHDF5{timestamp: event.Timestamp, evt_number: int32(event.EventID)}
	if err := writeEntryToTable(w.EventTable, stamp, w.EvtCounter); err != nil {
		return fmt.Errorf("write event metadata: %w", err)
	}
	w.EvtCounter++
	return nil
}

func writeTriggerChannels(dset *hdf5.Dataset, channels []uint16,
	pmtSensors map[uint16]uint16, fiberSensors map[uint16]uint16,
	sortedSensorIDs []uint16, evtCounter int) error {
	nTrgChs := len(sortedSensorIDs)
	posMap := make(map[uint16]int, nTrgChs)
	for i, sensorID := range sortedSensorIDs {
		posMap[sensorID] = i
	}
	trgChannels := make([]int16, nTrgChs)
	for _, elecid := range channels {
		sensorID, exists := pmtSensors[elecid]
		if !exists {
			// Normalize odd (HG) fiber elecIDs to even before lookup
			lookupID := elecid
			if elecid%2 == 1 {
				lookupID = elecid - 1
			}
			sensorID, exists = fiberSensors[lookupID]
		}
		if exists {
			if pos, ok := posMap[sensorID]; ok {
				trgChannels[pos] = 1
			}
		} else {
			fmt.Println("Trigger channel not found in mapping: ", elecid)
		}
	}
	return appendRows(dset, &trgChannels, evtCounter, []uint{1, uint(nTrgChs)})
}

func writeTriggerChannelsNoDB(dset *hdf5.Dataset, channels []uint16, sortedElecIDs []uint16, evtCounter int) error {
	nTrgChs := len(sortedElecIDs)
	posMap := make(map[uint16]int, nTrgChs)
	for i, elecID := range sortedElecIDs {
		posMap[elecID] = i
	}
	trgChannels := make([]int16, nTrgChs)
	for _, elecid := range channels {
		lookupID := elecid
		// Normalize odd (HG) fiber elecIDs to even before lookup
		if elecid%2 == 1 {
			if _, ok := posMap[elecid-1]; ok {
				lookupID = elecid - 1
			}
		}
		if pos, ok := posMap[lookupID]; ok {
			trgChannels[pos] = 1
		} else {
			fmt.Println("Trigger channel not found: ", elecid)
		}
	}
	return appendRows(dset, &trgChannels, evtCounter, []uint{1, uint(nTrgChs)})
}

func writeWaveforms(dset *hdf5.Dataset, waveforms map[uint16][]int16,
	order []SensorMappingHDF5, evtCounter int, nSensors int, nSamples int) error {
	data := make([]int16, nSensors*nSamples)
	for i, sensor := range order {
		// Geometry is already validated. An absent (suppressed) channel
		// copies zero samples, leaving the entire row zero-filled.
		copy(data[i*nSamples:(i+1)*nSamples], waveforms[uint16(sensor.channel)])
	}
	return appendRows(dset, &data, evtCounter, []uint{1, uint(nSensors), uint(nSamples)})
}

func writeSingleWaveform(dset *hdf5.Dataset, waveform *[]int16, evtCounter int) error {
	nSamples := len(*waveform)
	data := make([]int16, nSamples)
	for i, value := range *waveform {
		data[i] = value
	}
	return appendRows(dset, &data, evtCounter, []uint{1, uint(nSamples)})
}

func writeBaselines(dset *hdf5.Dataset, baselines map[uint16]uint16,
	order []SensorMappingHDF5, evtCounter int, nSensors int) error {
	data := make([]int16, nSensors)
	for i, sensor := range order {
		// Write only if the corresponding sensor has data
		// if not, the baseline will be zero
		if _, ok := baselines[uint16(sensor.channel)]; !ok {
			continue
		}
		data[i] = int16(baselines[uint16(sensor.channel)])
	}
	return appendRows(dset, &data, evtCounter, []uint{1, uint(nSensors)})
}

func (w *Writer) Close() error {
	var errs []error

	if w.EventTable != nil {
		if err := w.EventTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing event table: %w", err))
		}
	}
	if w.RunInfoTable != nil {
		if err := w.RunInfoTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing run info table: %w", err))
		}
	}
	if w.PmtWaveforms != nil {
		if err := w.PmtWaveforms.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PMT waveforms: %w", err))
		}
	}
	if w.Baselines != nil {
		if err := w.Baselines.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PMT baselines: %w", err))
		}
	}
	if w.SipmWaveforms != nil {
		if err := w.SipmWaveforms.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing SiPM waveforms: %w", err))
		}
	}
	if w.FiberWaveformsLG != nil {
		if err := w.FiberWaveformsLG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber LG waveforms: %w", err))
		}
	}
	if w.FiberWaveformsHG != nil {
		if err := w.FiberWaveformsHG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber HG waveforms: %w", err))
		}
	}
	if w.FiberBaselinesLG != nil {
		if err := w.FiberBaselinesLG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber LG baselines: %w", err))
		}
	}
	if w.FiberBaselinesHG != nil {
		if err := w.FiberBaselinesHG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber HG baselines: %w", err))
		}
	}
	if w.ExtTrgWaveform != nil {
		if err := w.ExtTrgWaveform.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing external trigger waveform: %w", err))
		}
	}
	if w.PmtSumWaveform != nil {
		if err := w.PmtSumWaveform.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PMT sum waveform: %w", err))
		}
	}
	if w.PmtSumBaseline != nil {
		if err := w.PmtSumBaseline.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PMT sum baselines: %w", err))
		}
	}
	if w.BlrWaveforms != nil {
		if err := w.BlrWaveforms.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing BLR waveforms: %w", err))
		}
	}
	if w.BlrBaselines != nil {
		if err := w.BlrBaselines.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing BLR baselines: %w", err))
		}
	}
	if w.PmtMappingTable != nil {
		if err := w.PmtMappingTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PMT mapping table: %w", err))
		}
	}
	if w.BlrMappingTable != nil {
		if err := w.BlrMappingTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing BLR mapping table: %w", err))
		}
	}
	if w.SipmMappingTable != nil {
		if err := w.SipmMappingTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing SiPM mapping table: %w", err))
		}
	}
	if w.FiberMappingTableLG != nil {
		if err := w.FiberMappingTableLG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber LG mapping table: %w", err))
		}
	}
	if w.FiberMappingTableHG != nil {
		if err := w.FiberMappingTableHG.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing Fiber HG mapping table: %w", err))
		}
	}
	if w.TriggerParamsTable != nil {
		if err := w.TriggerParamsTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing trigger params table: %w", err))
		}
	}
	if w.TriggerLostTable != nil {
		if err := w.TriggerLostTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing trigger lost table: %w", err))
		}
	}
	if w.TriggerTypeTable != nil {
		if err := w.TriggerTypeTable.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing trigger type table: %w", err))
		}
	}
	if w.TriggerChannels != nil {
		if err := w.TriggerChannels.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing trigger channels: %w", err))
		}
	}
	if w.RunGroup != nil {
		if err := w.RunGroup.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing run group: %w", err))
		}
	}
	if w.RDGroup != nil {
		if err := w.RDGroup.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing RD group: %w", err))
		}
	}
	if w.SensorsGroup != nil {
		if err := w.SensorsGroup.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing sensors group: %w", err))
		}
	}
	if w.TriggerGroup != nil {
		if err := w.TriggerGroup.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing trigger group: %w", err))
		}
	}
	if w.File != nil {
		if err := w.File.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing file: %w", err))
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (w *Writer) writeTriggerConfiguration(params TriggerData) error {
	t := reflect.TypeOf(params)
	n := t.NumField()
	entries := make([]TriggerParamsHDF5, n)

	fieldsToWrite := 0
	for i := 0; i < n; i++ {
		f := t.Field(i)
		paramName := f.Tag.Get("hdf5")
		// Write only single-value fields, not the slices with trigger channels
		switch {
		case f.Type.Kind() == reflect.Uint16:
			value := reflect.ValueOf(params).Field(i).Interface().(uint16)
			entry := TriggerParamsHDF5{
				paramStr: convertToHdf5String(paramName),
				value:    int32(value),
			}
			entries[fieldsToWrite] = entry
			fieldsToWrite++
		case f.Type.Kind() == reflect.Uint32:
			value := reflect.ValueOf(params).Field(i).Interface().(uint32)
			entry := TriggerParamsHDF5{
				paramStr: convertToHdf5String(paramName),
				value:    int32(value),
			}
			entries[fieldsToWrite] = entry
			fieldsToWrite++
		}
	}
	toWrite := entries[:fieldsToWrite]
	return writeArrayToTable(w.TriggerParamsTable, &toWrite, w.EvtCounter)
}

// EventWriter appends one decoded event to an output stream.
type EventWriter interface {
	WriteEvent(*EventType) error
}

// ProcessDecodedEvent routes eligible events and returns the selected writer's error.
func ProcessDecodedEvent(event EventType, configuration Configuration, writer, writer2 EventWriter) error {
	if !configuration.WriteData || event.Error {
		return nil
	}
	if configuration.SplitTrg {
		switch int(event.TriggerType) {
		case configuration.TrgCode1:
		case configuration.TrgCode2:
			writer = writer2
		default:
			return nil
		}
	}
	return writer.WriteEvent(&event)
}
