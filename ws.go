package gotify

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// A small WebSocket client (RFC 6455), enough for Gotify's /stream: it reads
// text messages, answers pings and closes cleanly. The handshake goes through
// net/http, so proxies, TLS settings and custom transports apply.

const (
	opCont   = 0x0
	opText   = 0x1
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA
)

// maxWSMessage caps one incoming message.
const maxWSMessage = 32 << 20

// writeTimeout bounds one frame write.
const writeTimeout = 10 * time.Second

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func wsKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b[:]), nil
}

func wsAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

type wsConn struct {
	rwc    io.ReadWriteCloser
	r      *bufio.Reader
	wmu    sync.Mutex
	closed bool
}

func newWSConn(rwc io.ReadWriteCloser) *wsConn {
	return &wsConn{rwc: rwc, r: bufio.NewReaderSize(rwc, 4096)}
}

var errWSClosed = errors.New("gotify: websocket closed")

// writeFrame sends one masked frame, as a client must.
func (w *wsConn) writeFrame(op byte, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closed {
		return errWSClosed
	}
	hdr := make([]byte, 0, 14)
	hdr = append(hdr, 0x80|op)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	hdr = append(hdr, mask[:]...)
	buf := make([]byte, len(hdr)+n)
	copy(buf, hdr)
	for i, b := range payload {
		buf[len(hdr)+i] = b ^ mask[i%4]
	}
	// A write that hangs (a half-open peer with a full send buffer) closes the
	// connection, so the reader and Close never wait on it forever.
	t := time.AfterFunc(writeTimeout, func() { _ = w.rwc.Close() })
	_, err := w.rwc.Write(buf)
	t.Stop()
	return err
}

// close sends a close frame (best effort) and closes the connection.
func (w *wsConn) close(code uint16) {
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], code)
	_ = w.writeFrame(opClose, p[:])
	w.wmu.Lock()
	w.closed = true
	w.wmu.Unlock()
	_ = w.rwc.Close()
}

// readMessage returns the next text message. It answers pings, skips binary
// messages and returns io.EOF when the server closes the socket.
func (w *wsConn) readMessage(onFrame func()) ([]byte, error) {
	var msg []byte
	var msgOp byte
	inMsg := false
	for {
		var h [2]byte
		if _, err := io.ReadFull(w.r, h[:]); err != nil {
			return nil, err
		}
		if onFrame != nil {
			onFrame()
		}
		fin := h[0]&0x80 != 0
		if h[0]&0x70 != 0 {
			return nil, errors.New("gotify: websocket frame uses reserved bits")
		}
		op := h[0] & 0x0F
		if h[1]&0x80 != 0 {
			return nil, errors.New("gotify: websocket server sent a masked frame")
		}
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.r, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if op >= opClose {
			if n > 125 || !fin {
				return nil, errors.New("gotify: bad websocket control frame")
			}
			p := make([]byte, n)
			if _, err := io.ReadFull(w.r, p); err != nil {
				return nil, err
			}
			switch op {
			case opClose:
				code := uint16(1000)
				if len(p) >= 2 {
					code = binary.BigEndian.Uint16(p[:2])
				}
				if code == 1005 || code == 1006 || code == 1015 {
					code = 1000
				}
				w.close(code)
				return nil, io.EOF
			case opPing:
				if err := w.writeFrame(opPong, p); err != nil {
					return nil, err
				}
			case opPong:
			default:
				return nil, fmt.Errorf("gotify: unknown websocket opcode %d", op)
			}
			continue
		}
		if n > maxWSMessage || uint64(len(msg))+n > maxWSMessage {
			return nil, fmt.Errorf("gotify: websocket message larger than %d bytes", maxWSMessage)
		}
		switch op {
		case opText, opBinary:
			if inMsg {
				return nil, errors.New("gotify: websocket message started inside another")
			}
			inMsg, msgOp, msg = true, op, msg[:0]
		case opCont:
			if !inMsg {
				return nil, errors.New("gotify: websocket continuation without a message")
			}
		default:
			return nil, fmt.Errorf("gotify: unknown websocket opcode %d", op)
		}
		start := len(msg)
		msg = append(msg, make([]byte, n)...)
		if _, err := io.ReadFull(w.r, msg[start:]); err != nil {
			return nil, err
		}
		if fin {
			inMsg = false
			if msgOp == opText {
				return msg, nil
			}
			msg = msg[:0]
		}
	}
}
