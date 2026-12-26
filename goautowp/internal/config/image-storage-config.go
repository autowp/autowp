package config

type FitType int

const (
	FitTypeInner   FitType = 0
	FitTypeOuter   FitType = 1
	FitTypeMaximum FitType = 2
)

type ImageStorageNamingStrategyConfig struct {
	Strategy string `yaml:"strategy"`
	Options  struct {
		Deep int `yaml:"deep"`
	} `yaml:"options"`
}

type ImageStorageDirConfig struct {
	StorageClass   string                           `yaml:"storage-class"`
	NamingStrategy ImageStorageNamingStrategyConfig `yaml:"naming-strategy"`
	Bucket         string                           `yaml:"bucket"`
}

type ImageStorageConfig struct {
	Dirs    map[string]ImageStorageDirConfig           `yaml:"dirs"`
	Formats map[string]ImageStorageSamplerFormatConfig `yaml:"formats"`
	S3      struct {
		Region      string `yaml:"region"`
		Endpoint    string `yaml:"endpoint"`
		Credentials struct {
			Key    string `yaml:"key"`
			Secret string `yaml:"secret"`
		} `yaml:"credentials"`
		UsePathStyleEndpoint bool `yaml:"use_path_style_endpoint"`
	} `yaml:"s3"`
	SrcOverride struct {
		Host   string `yaml:"host"`
		Scheme string `yaml:"scheme"`
	} `yaml:"src-override"`
}

type ImageStorageSamplerFormatConfig struct {
	FitType          FitType `yaml:"fit-type"`
	Width            int     `yaml:"width"`
	Height           int     `yaml:"height"`
	Background       string  `yaml:"background"`
	Strip            bool    `yaml:"strip"`
	ReduceOnly       bool    `yaml:"reduce-only"`
	ProportionalCrop bool    `yaml:"proportional-crop"`
	Format           string  `yaml:"format"`
	IgnoreCrop       bool    `yaml:"ignore-crop"`
	Widest           float64 `yaml:"widest"`
	Highest          float64 `yaml:"highest"`
	Quality          uint    `yaml:"quality"`
}
