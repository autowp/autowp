package storage

import (
	"errors"

	"github.com/autowp/goautowp/internal/config"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

var errUnknownNamingStrategy = errors.New("unknown naming strategy")

type Dir struct {
	storageClass   types.StorageClass
	bucket         string
	namingStrategy NamingStrategy
}

func NewDir(bucket string, config config.ImageStorageNamingStrategyConfig) (*Dir, error) {
	var strategy NamingStrategy

	switch config.Strategy {
	case NamingStrategyTypeSerial:
		strategy = NamingStrategySerial{
			deep: config.Options.Deep,
		}
	case NamingStrategyTypePattern:
		strategy = NamingStrategyPattern{}
	}

	if strategy == nil {
		return nil, errUnknownNamingStrategy
	}

	return &Dir{
		bucket:         bucket,
		namingStrategy: strategy,
	}, nil
}

func (d *Dir) Bucket() string {
	return d.bucket
}

func (d *Dir) NamingStrategy() NamingStrategy {
	return d.namingStrategy
}
