package decoder

// TriggerLinkConfig supplies settings omitted from the 12-slot trigger bitmap.
type TriggerLinkConfig struct {
	HighGainMask uint16 `json:"high_gain_mask"` // BF only, register 0x15, one bit per slot.
	Sum          bool   `json:"sum"`            // Register 0x10 bit 15 replaces slot 11.
}

// BFTriggerConfig retains source compatibility with BF-only configurations.
type BFTriggerConfig = TriggerLinkConfig

type Configuration struct {
	MaxEvents        int            `json:"max_events"`
	Verbosity        int            `json:"verbosity"`
	ExtTrigger       int            `json:"ext_trigger"`
	PmtSumCh         int            `json:"pmt_sum_ch"`
	FileIn           string         `json:"file_in"`
	FileOut          string         `json:"file_out"`
	FileOut2         string         `json:"file_out2"`
	TrgCode1         int            `json:"trg_code1"`
	TrgCode2         int            `json:"trg_code2"`
	ReadPMTs         bool           `json:"read_pmts"`
	ReadSiPMs        bool           `json:"read_sipms"`
	ReadFibers       bool           `json:"read_fibers"`
	ReadTrigger      bool           `json:"read_trigger"`
	SplitTrg         bool           `json:"split_trg"`
	NoDB             bool           `json:"no_db"`
	Discard          bool           `json:"discard"`
	Skip             int            `json:"skip"`
	Host             string         `json:"host"`
	User             string         `json:"user"`
	Passwd           string         `json:"pass"`
	DBName           string         `json:"dbname"`
	NumWorkers       int            `json:"num_workers"`
	WriteData        bool           `json:"write_data"`
	Parallel         bool           `json:"parallel"`
	UseBlosc         bool           `json:"use_blosc"`
	CompressionLevel int            `json:"compression_level"`
	BloscAlgorithm   BloscAlgorithm `json:"blosc_algorithm"`
	BloscShuffle     BloscShuffle   `json:"blosc_shuffle"`

	// Zero-based TRG link (0..3). Omitted links use LG pairing and no SUM.
	TriggerLinks map[uint16]TriggerLinkConfig `json:"trigger_links,omitempty"`
	// Legacy settings. Each link may appear in only one map.
	BFTriggers map[uint16]BFTriggerConfig `json:"bf_triggers,omitempty"`

	// Supply the fixed electronics order for no_db SiPM output. An empty
	// list disables SiPM rows. Omit it only for unsuppressed SiPM data.
	SipmElectronicsIDs []uint16 `json:"sipm_electronics_ids"`
}

var configuration Configuration

func GetConfiguration() Configuration {
	return configuration
}

func SetConfiguration(config Configuration) {
	configuration = config
}
