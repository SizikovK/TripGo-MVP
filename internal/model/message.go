package model

type Header struct {
	Key   string
	Value []byte
}
type Message struct {
	Topic     string
	Partition int32
	Offset    int64
	Key       []byte
	Value     []byte
	Headers   []Header
}
