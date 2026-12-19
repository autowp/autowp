package storage

type Image struct {
	id         int32
	width      int32
	height     int32
	filepath   string
	filesize   int32
	src        string
	dir        string
	cropLeft   uint16
	cropTop    uint16
	cropWidth  uint16
	cropHeight uint16
}

func (s Image) ID() int32 {
	return s.id
}

func (s Image) Src() string {
	return s.src
}

func (s Image) Width() int32 {
	return s.width
}

func (s Image) Height() int32 {
	return s.height
}

func (s Image) FileSize() int32 {
	return s.filesize
}

func (s Image) Dir() string {
	return s.dir
}

func (s Image) Filepath() string {
	return s.filepath
}

func (s Image) CropLeft() uint16 {
	return s.cropLeft
}

func (s Image) CropTop() uint16 {
	return s.cropTop
}

func (s Image) CropWidth() uint16 {
	return s.cropWidth
}

func (s Image) CropHeight() uint16 {
	return s.cropHeight
}
