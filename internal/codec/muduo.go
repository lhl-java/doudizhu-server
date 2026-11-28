package codec

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"io"

	"google.golang.org/protobuf/proto"
)

const (
	headerLen     = 4
	minMessageLen = 2*headerLen + 2
	maxFrameLen   = 16 * 1024 * 1024
)

// Frame is a Muduo-compatible Protobuf wire envelope shared by native TCP
// (PC/Android/iOS) and binary WebSocket (WebGL/WeChat Mini-Game):
//
//	[len:int32 BE][nameLen:int32 BE][typeName\0][body][adler32:int32 BE]
type Frame struct {
	TypeName string
	Payload  []byte
}

func EncodeRaw(typeName string, body []byte) ([]byte, error) {
	if typeName == "" {
		return nil, errors.New("muduo codec: empty typeName")
	}
	nameLen := len(typeName) + 1
	frameLen := headerLen + nameLen + len(body) + headerLen
	buf := make([]byte, headerLen+frameLen)

	binary.BigEndian.PutUint32(buf[0:4], uint32(frameLen))
	p := headerLen
	binary.BigEndian.PutUint32(buf[p:p+4], uint32(nameLen))
	p += 4
	copy(buf[p:], typeName)
	p += len(typeName)
	buf[p] = 0
	p++
	copy(buf[p:], body)
	p += len(body)

	sum := adler32.Checksum(buf[headerLen:p])
	binary.BigEndian.PutUint32(buf[p:p+4], sum)
	return buf, nil
}

func EncodeMessage(msg proto.Message) ([]byte, error) {
	body, err := proto.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return EncodeRaw(string(msg.ProtoReflect().Descriptor().FullName()), body)
}

func DecodeFrameBytes(buf []byte) (Frame, int, error) {
	if len(buf) < minMessageLen+headerLen {
		return Frame{}, 0, io.ErrShortBuffer
	}
	frameLen := int(binary.BigEndian.Uint32(buf[0:4]))
	if frameLen < minMessageLen || frameLen > maxFrameLen {
		return Frame{}, 0, fmt.Errorf("muduo codec: invalid frame length %d", frameLen)
	}
	total := headerLen + frameLen
	if len(buf) < total {
		return Frame{}, 0, io.ErrShortBuffer
	}

	p := headerLen
	nameLen := int(binary.BigEndian.Uint32(buf[p : p+4]))
	p += 4
	if nameLen <= 0 || nameLen > frameLen-2*headerLen {
		return Frame{}, 0, fmt.Errorf("muduo codec: invalid nameLen %d", nameLen)
	}
	typeName := string(buf[p : p+nameLen-1])
	p += nameLen

	bodyLen := frameLen - headerLen - nameLen - headerLen
	body := make([]byte, bodyLen)
	copy(body, buf[p:p+bodyLen])
	p += bodyLen

	expected := binary.BigEndian.Uint32(buf[p : p+4])
	actual := adler32.Checksum(buf[headerLen : headerLen+frameLen-headerLen])
	if expected != actual {
		return Frame{}, 0, fmt.Errorf("muduo codec: adler32 mismatch for %s", typeName)
	}
	return Frame{TypeName: typeName, Payload: body}, total, nil
}

func ReadStreamFrame(r io.Reader) (Frame, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return Frame{}, err
	}
	frameLen := int(binary.BigEndian.Uint32(lenBuf[:]))
	if frameLen < minMessageLen || frameLen > maxFrameLen {
		return Frame{}, fmt.Errorf("muduo codec: invalid stream frame length %d", frameLen)
	}
	full := make([]byte, headerLen+frameLen)
	copy(full[0:4], lenBuf[:])
	if _, err := io.ReadFull(r, full[4:]); err != nil {
		return Frame{}, err
	}
	frame, _, err := DecodeFrameBytes(full)
	return frame, err
}
