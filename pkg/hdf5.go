package decoder

import (
	"errors"
	"fmt"
	"github.com/next-exp/hdf5-go"
)

type EventDataHDF5 struct {
	evt_number int32
	timestamp  uint64
}

type TriggerLostHDF5 struct {
	triggerLost1 int32
	triggerLost2 int32
}

type TriggerTypeHDF5 struct {
	trigger_type int32
}

type RunInfoHDF5 struct {
	run_number int32
}

type TriggerParamsHDF5 struct {
	paramStr [STRLEN]byte
	value    int32
}

type SensorMappingHDF5 struct {
	channel  int32
	sensorID int32
}

const STRLEN = 20

func convertToHdf5String(s string) [STRLEN]byte {
	var byteArray [STRLEN]byte
	copy(byteArray[:], s)
	return byteArray
}

func openFile(fname string) (*hdf5.File, error) {
	f, err := hdf5.CreateFile(fname, hdf5.F_ACC_TRUNC)
	if err != nil {
		logger.Error(err.Error())
		err = &ErrOpenFile{
			Filename: fname,
			Err:      err,
		}
	}
	return f, err
}

func createGroup(file *hdf5.File, groupName string) (*hdf5.Group, error) {
	g, err := file.CreateGroup(groupName)
	if err != nil {
		logger.Error(err.Error())
		err = &ErrCreateGroup{
			GroupName: groupName,
			Err:       err,
		}
	}
	return g, err
}

func create3dArray(group *hdf5.Group, name string, nSensors, nSamples int) (*hdf5.Dataset, error) {
	return createArray(group, name, []uint{0, uint(nSensors), uint(nSamples)}, []uint{1, uint(min(50, nSensors)), uint(nSamples)})
}

func create2dArray(group *hdf5.Group, name string, nSensors int) (*hdf5.Dataset, error) {
	return createArray(group, name, []uint{0, uint(nSensors)}, []uint{1, uint(max(1, min(32768, nSensors)))})
}

func createArray(group *hdf5.Group, name string, dims, chunks []uint) (dataset *hdf5.Dataset, err error) {
	maxDims := append([]uint(nil), dims...)
	maxDims[0] = ^uint(0)
	space, err := hdf5.CreateSimpleDataspace(dims, maxDims)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, space.Close()) }()
	plist, err := hdf5.NewPropList(hdf5.P_DATASET_CREATE)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, plist.Close()) }()
	if err = plist.SetChunk(chunks); err != nil {
		return nil, err
	}
	if err = configureCompression(plist); err != nil {
		return nil, err
	}
	return group.CreateDatasetWith(name, hdf5.T_NATIVE_INT16, space, plist)
}

func configureCompression(plist *hdf5.PropList) error {
	if configuration.UseBlosc {
		return hdf5.ConfigureBloscFilter(plist, configuration.BloscAlgorithm.Code, configuration.CompressionLevel, configuration.BloscShuffle.Code)
	}
	return plist.SetDeflate(configuration.CompressionLevel)
}

func createTable(group *hdf5.Group, name string, datatype interface{}) (dataset *hdf5.Dataset, err error) {
	defer func() {
		if err != nil {
			err = &ErrCreateTable{TableName: name, Err: err}
		}
	}()
	space, err := hdf5.CreateSimpleDataspace([]uint{0}, []uint{^uint(0)})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, space.Close()) }()
	plist, err := hdf5.NewPropList(hdf5.P_DATASET_CREATE)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, plist.Close()) }()
	if err = plist.SetChunk([]uint{32768}); err != nil {
		return nil, err
	}
	if err = configureCompression(plist); err != nil {
		return nil, err
	}
	dtype, err := hdf5.NewDatatypeFromValue(datatype)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dtype.Close()) }()
	return group.CreateDatasetWith(name, dtype, space, plist)
}

func writeEntryToTable[T any](dataset *hdf5.Dataset, data T, evtCounter int) error {
	array := []T{data}
	return writeArrayToTable(dataset, &array, evtCounter)
}

func writeArrayToTable[T any](dataset *hdf5.Dataset, data *[]T, evtCounter int) error {
	if len(*data) == 0 {
		return nil
	}
	return appendRows(dataset, data, evtCounter, []uint{uint(len(*data))})
}

// The writer validates all shapes before starting an event. Only dimension 0
// grows. Stop immediately on failure so a partial event can never be acknowledged.
func appendRows(dataset *hdf5.Dataset, data any, event int, count []uint) (err error) {
	if dataset == nil {
		return errors.New("missing HDF5 dataset")
	}
	size := append([]uint(nil), count...)
	size[0] += uint(event)
	if err = dataset.Resize(size); err != nil {
		return fmt.Errorf("resize to %v: %w", size, err)
	}
	for _, n := range count {
		if n == 0 {
			return nil
		}
	}
	space := dataset.Space()
	if space == nil {
		return errors.New("get HDF5 dataset space")
	}
	defer func() { err = errors.Join(err, space.Close()) }()
	start := make([]uint, len(count))
	start[0] = uint(event)
	if err = space.SelectHyperslab(start, nil, count, nil); err != nil {
		return fmt.Errorf("select rows: %w", err)
	}
	memory, err := hdf5.CreateSimpleDataspace(count, nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, memory.Close()) }()
	return dataset.WriteSubset(data, memory, space)
}
