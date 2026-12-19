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
		Id:         int32(image.ID()), //nolint:gosec // Preserve the protobuf image ID type.
		Src:        image.Src(),
		Width:      int32(image.Width()),    //nolint:gosec // Pixel dimensions fit in int32.
		Height:     int32(image.Height()),   //nolint:gosec // Pixel dimensions fit in int32.
		Filesize:   int32(image.FileSize()), //nolint:gosec // The protobuf file size field is int32.
		CropLeft:   int32(image.CropLeft()),
		CropTop:    int32(image.CropTop()),
		CropWidth:  int32(image.CropWidth()),
		CropHeight: int32(image.CropHeight()),
	}
}
