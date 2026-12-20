package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"time"

	"github.com/autowp/goautowp/internal/logging"
	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// MigrationsConfig MigrationsConfig.
type MigrationsConfig struct {
	DSN string `yaml:"dsn"`
	Dir string `yaml:"dir"`
}

// PostgresPoolConfig bounds the *sql.DB connection pool shared by every request in this process -
// left at Go's unbounded default, a burst of concurrent requests can open enough connections to
// hit Postgres' own max_connections before any single one of them is overloaded.
type PostgresPoolConfig struct {
	MaxOpenConns    int           `yaml:"max-open-conns"`
	MaxIdleConns    int           `yaml:"max-idle-conns"`
	ConnMaxLifetime time.Duration `yaml:"conn-max-lifetime"`
	ConnMaxIdleTime time.Duration `yaml:"conn-max-idle-time"`
}

// LanguageConfig LanguageConfig.
type LanguageConfig struct {
	Hostname string   `yaml:"hostname"`
	Timezone string   `yaml:"timezone"`
	Name     string   `yaml:"name"`
	Flag     string   `yaml:"flag"`
	Aliases  []string `yaml:"aliases"`
}

// KeycloakConfig KeycloakConfig.
type KeycloakConfig struct {
	URL          string `yaml:"url"`
	ClientID     string `yaml:"client-id"`
	ClientSecret string `yaml:"client-secret"`
	Realm        string `yaml:"realm"`
}

// SMTPConfig SMTPConfig.
type SMTPConfig struct {
	Hostname string `yaml:"hostname"`
	Port     int    `yaml:"port"`
	SSL      bool   `yaml:"ssl"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// FileStorageConfig FileStorageConfig.
type FileStorageConfig struct {
	S3     S3Config `yaml:"s3"`
	Bucket string   `yaml:"bucket"`
}

// S3Config S3Config.
type S3Config struct {
	Credentials          S3CredentialsConfig `yaml:"credentials"`
	Region               string              `yaml:"region"`
	Endpoint             string              `yaml:"endpoint"`
	UsePathStyleEndpoint bool                `yaml:"use_path_style_endpoint"`
}

// S3CredentialsConfig S3CredentialsConfig.
type S3CredentialsConfig struct {
	Key    string `yaml:"key"`
	Secret string `yaml:"secret"`
}

// DuplicateFinderConfig DuplicateFinderConfig.
type DuplicateFinderConfig struct {
	Queue string `yaml:"queue"`
}

// RestCorsConfig RestCorsConfig.
type RestCorsConfig struct {
	Origin []string `yaml:"origin"`
}

// RestConfig RestConfig.
type RestConfig struct {
	Listen string         `yaml:"listen"`
	Cors   RestCorsConfig `yaml:"cors"`
}

// RecaptchaConfig RecaptchaConfig.
type RecaptchaConfig struct {
	PublicKey  string `yaml:"public-key"`
	PrivateKey string `yaml:"private-key"`
}

// FeedbackConfig FeedbackConfig.
type FeedbackConfig struct {
	From    string   `yaml:"from"`
	To      []string `yaml:"to"`
	Subject string   `yaml:"subject"`
}

type TelegramConfig struct {
	AccessToken  string `yaml:"access-token"`
	WebHook      string `yaml:"webhook"`
	WebhookToken string `yaml:"webhook-token"`
}

type AboutConfig struct {
	Developer      string `yaml:"developer"`
	FrTranslator   string `yaml:"fr-translator"`
	ZhTranslator   string `yaml:"zh-translator"`
	BeTranslator   string `yaml:"be-translator"`
	PtBrTranslator string `yaml:"pt-br-translator"`
}

type YoomoneyConfig struct {
	Secret string `yaml:"secret"`
	Price  string `yaml:"price"`
}

type GRPCConfig struct {
	Listen string `yaml:"listen"`
	// SlowCallThreshold makes calls that take at least this long visible in the log at warn level
	// (see SlowCallUnaryServerInterceptor); the middleware logger reports finished calls at info,
	// which production's log level hides. 0 turns it off.
	SlowCallThreshold time.Duration `yaml:"slow-call-threshold"`
}

type MetricsConfig struct {
	Listen string `yaml:"listen"`
}

type AttrsAttrs struct {
	AttrsUpdateValuesQueue string `yaml:"update_values_queue"`
}

// Config Application config definition.
type Config struct {
	// GinMode is gin.DebugMode/TestMode/ReleaseMode. Applied at startup (see cmd/goautowp), where
	// the --ginmode flag overrides it when passed explicitly - without this the key that every
	// deployment sets in its config.yaml went nowhere and gin ran in debug mode in production.
	GinMode            string                    `yaml:"gin-mode"`
	GRPC               GRPCConfig                `yaml:"grpc"`
	Metrics            MetricsConfig             `yaml:"metrics"`
	Attrs              AttrsAttrs                `yaml:"attrs"`
	PublicRest         RestConfig                `yaml:"public-rest"`
	DuplicateFinder    DuplicateFinderConfig     `yaml:"duplicate_finder"`
	FileStorage        FileStorageConfig         `yaml:"file-storage"`
	RabbitMQ           string                    `yaml:"rabbitmq"`
	MonitoringQueue    string                    `yaml:"monitoring_queue"`
	Telegram           TelegramConfig            `yaml:"telegram"`
	PostgresDSN        string                    `yaml:"postgres-dsn"`
	PostgresPool       PostgresPoolConfig        `yaml:"postgres-pool"`
	PostgresMigrations MigrationsConfig          `yaml:"postgres-migrations"`
	Recaptcha          RecaptchaConfig           `yaml:"recaptcha"`
	MockEmailSender    bool                      `yaml:"mock-email-sender"`
	SMTP               SMTPConfig                `yaml:"smtp"`
	Feedback           FeedbackConfig            `yaml:"feedback"`
	Keycloak           KeycloakConfig            `yaml:"keycloak"`
	UsersSalt          string                    `yaml:"users-salt"`
	EmailSalt          string                    `yaml:"email-salt"`
	Languages          map[string]LanguageConfig `yaml:"languages"`
	Captcha            bool                      `yaml:"captcha"`
	ImageStorage       ImageStorageConfig        `yaml:"image-storage"`
	Redis              string                    `yaml:"redis"`
	DonationsVodPrice  int32                     `yaml:"donations-vod-price"`
	About              AboutConfig               `yaml:"about"`
	ContentLanguages   []string                  `yaml:"content-languages"`
	MessageInterval    int64                     `yaml:"message-interval"`
	MostsMinCarsCount  int                       `yaml:"mosts-min-cars-count"`
	YoomoneyConfig     YoomoneyConfig            `yaml:"yoomoney"`
	TrustedNetwork     string                    `yaml:"trusted-network"`
}

var (
	errInvalidDocument   = errors.New("expected a single YAML mapping")
	errExpectedInteger   = errors.New("expected an integer, got a floating-point value")
	errNegativePoolLimit = errors.New("postgres-pool connection limits must be nonnegative")
	errIdleLimit         = errors.New("postgres-pool.max-idle-conns exceeds max-open-conns")
	errNegativePrice     = errors.New("donations-vod-price must be nonnegative")
)

// Both YAML and mapstructure otherwise silently truncate fractional values.
func rejectFloatToInteger(from, to reflect.Kind, value any) (any, error) {
	if from == reflect.Float64 && to >= reflect.Int && to <= reflect.Uint64 {
		return nil, errExpectedInteger
	}

	return value, nil
}

// Validate each layer before Viper merges it. A merge can discard unknown empty
// objects and incompatible overrides such as a scalar in place of a mapping.
func validateYAML(data []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	var layer *Config

	err := decoder.Decode(&layer)
	if err != nil {
		return fmt.Errorf("decode YAML: %w", err)
	}

	if layer == nil || !errors.Is(decoder.Decode(new(yaml.Node)), io.EOF) {
		return errInvalidDocument
	}

	return nil
}

// ReadConfig merges defaults with the supplied YAML or the local config file.
// It does not resolve credentials, so CI can validate a rendered Secret offline.
func ReadConfig(path string, override io.Reader) (Config, error) {
	dir := os.DirFS(path)

	defaults, err := fs.ReadFile(dir, "defaults.yaml")
	if err != nil {
		return Config{}, fmt.Errorf("read defaults: %w", err)
	}

	var data []byte
	if override == nil {
		data, err = fs.ReadFile(dir, "config.yaml")
	} else {
		data, err = io.ReadAll(override)
	}

	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	return decodeConfig(defaults, data)
}

func decodeConfig(defaults, data []byte) (Config, error) {
	err := validateYAML(defaults)
	if err != nil {
		return Config{}, fmt.Errorf("defaults.yaml: %w", err)
	}

	err = validateYAML(data)
	if err != nil {
		return Config{}, fmt.Errorf("config.yaml: %w", err)
	}

	settings := viper.New()
	settings.SetConfigType("yaml")

	err = settings.ReadConfig(bytes.NewReader(defaults))
	if err != nil {
		return Config{}, fmt.Errorf("read defaults: %w", err)
	}

	err = settings.MergeConfig(bytes.NewReader(data))
	if err != nil {
		return Config{}, fmt.Errorf("merge config: %w", err)
	}

	var cfg Config

	err = settings.UnmarshalExact(&cfg, func(options *mapstructure.DecoderConfig) {
		options.TagName = "yaml"
		options.WeaklyTypedInput = false
		options.DecodeHook = mapstructure.ComposeDecodeHookFunc(
			rejectFloatToInteger,
			mapstructure.StringToTimeDurationHookFunc(),
		)
	})
	if err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}

	pool := cfg.PostgresPool
	if pool.MaxOpenConns < 0 || pool.MaxIdleConns < 0 {
		return Config{}, errNegativePoolLimit
	}

	// database/sql treats zero as unlimited and silently caps idle connections otherwise.
	if pool.MaxOpenConns > 0 && pool.MaxIdleConns > pool.MaxOpenConns {
		return Config{}, errIdleLimit
	}

	if cfg.DonationsVodPrice < 0 {
		return Config{}, errNegativePrice
	}

	return cfg, nil
}

// LoadConfig loads the application configuration and resolves runtime credentials.
func LoadConfig(path string) Config {
	cfg, err := ReadConfig(path, nil)
	if err != nil {
		panic(err)
	}

	cfg.RabbitMQ, err = rabbitMQURL(cfg.RabbitMQ)
	if err != nil {
		panic(fmt.Errorf("load rabbitmq credentials: %w", err))
	}

	return cfg
}

// ValidateConfig ValidateConfig.
func ValidateConfig(config Config) {
	if config.DuplicateFinder.Queue == "" {
		logging.Error("DuplicateFinderQueue not provided")
	}

	if config.RabbitMQ == "" {
		logging.Error("Address not provided")
	}

	if config.MonitoringQueue == "" {
		logging.Error("MonitoringQueue not provided")
	}
}
