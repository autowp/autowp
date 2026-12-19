package imagemapper

import (
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/image/storage"
)

func FromStorage(image *storage.Image) *pb.Image {
	if image == nil {
		return nil
	}

	return &pb.Image{
		Id:         image.ID(),
		Src:        image.Src(),
		Width:      image.Width(),
		Height:     image.Height(),
		Filesize:   image.FileSize(),
		CropLeft:   int32(image.CropLeft()),
		CropTop:    int32(image.CropTop()),
		CropWidth:  int32(image.CropWidth()),
		CropHeight: int32(image.CropHeight()),
	}
}
