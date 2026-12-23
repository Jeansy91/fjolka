package cast

// The CASTV2 framing: a 4 byte big endian length followed by a protobuf
// CastMessage. Only the few string fields are needed, so it is encoded here.

import (
	"encoding/binary"
	"errors"
	"io"
)

const maxFrame = 64 << 10

var errFrame = errors.New("invalid cast message")

// message is a CastMessage with a string payload.
type message struct {
	Source, Destination, Namespace, Payload string
}

func appendString(b []byte, field int, s string) []byte {
	b = binary.AppendUvarint(b, uint64(field)<<3|2) //nolint:gosec // field numbers are small constants
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

// encode returns the frame of a message, length included.
func encode(m message) ([]byte, error) {
	if len(m.Payload) > maxFrame {
		return nil, errFrame
	}
	b := make([]byte, 4, 64+len(m.Payload))
	b = append(b, 1<<3, 0) // protocol_version CASTV2_1_0
	b = appendString(b, 2, m.Source)
	b = appendString(b, 3, m.Destination)
	b = appendString(b, 4, m.Namespace)
	b = append(b, 5<<3, 0) // payload_type STRING
	b = appendString(b, 6, m.Payload)
	if len(b)-4 > maxFrame {
		return nil, errFrame
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)-4)) //nolint:gosec // bounded by maxFrame
	return b, nil
}

func decode(b []byte) (message, error) {
	var m message
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return m, errFrame
		}
		b = b[n:]
		var skip uint64
		switch tag & 7 {
		case 0:
			if _, n = binary.Uvarint(b); n <= 0 {
				return m, errFrame
			}
			b = b[n:]
			continue
		case 1:
			skip = 8
		case 5:
			skip = 4
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) { //nolint:gosec // n is at most len(b)
				return m, errFrame
			}
			s := string(b[n : n+int(l)]) //nolint:gosec // l fits, checked above
			switch tag >> 3 {
			case 2:
				m.Source = s
			case 3:
				m.Destination = s
			case 4:
				m.Namespace = s
			case 6:
				m.Payload = s
			}
			b = b[n+int(l):] //nolint:gosec // l fits, checked above
			continue
		default:
			return m, errFrame
		}
		if skip > uint64(len(b)) {
			return m, errFrame
		}
		b = b[skip:]
	}
	return m, nil
}

func readFrame(r io.Reader) (message, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return message{}, err
	}
	size := binary.BigEndian.Uint32(head[:])
	if size > maxFrame {
		return message{}, errFrame
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return message{}, err
	}
	return decode(body)
}
