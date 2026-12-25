package channel

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DialRelay 向会合服务器申请一条中继连接。
//
// 协议刻意做得很土：一条 TCP 连接上先发一段极简 HTTP 请求（GET /relay?session=&role=），
// 服务器 200 之后双方就把它当裸管道用，后面全是长度前缀的通道报文。
// 这样做的好处是不需要 TLS、不需要 WebSocket 库，nginx 也能反代（配 upgrade 直通）。
func DialRelay(baseURL, token string, session [8]byte, role string, timeout time.Duration) (net.Conn, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("会合地址不对: %w", err)
	}
	if u.Scheme == "https" {
		return nil, fmt.Errorf("中继目前只支持 http（https 还没接 TLS）")
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn, err := net.DialTimeout("tcp", host, timeout)
	if err != nil {
		return nil, fmt.Errorf("连不上中继服务器 %s: %w", host, err)
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	path := fmt.Sprintf("/relay?session=%s&role=%s", hex.EncodeToString(session[:]), role)
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nX-Token: %s\r\nConnection: Upgrade\r\nUpgrade: yunremote-relay\r\n\r\n",
		path, host, token)
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("发送中继请求失败: %w", err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("读中继响应失败: %w", err)
	}
	if !strings.Contains(status, " 200") {
		_ = conn.Close()
		return nil, fmt.Errorf("中继服务器拒绝: %s", strings.TrimSpace(status))
	}
	// 吃掉响应头剩余部分
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("读中继响应头失败: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	_ = conn.SetDeadline(time.Time{})
	return &bufferedConn{Conn: conn, r: br}, nil
}

// bufferedConn 把 bufio 里可能已经读进缓存的字节接回来，避免丢包头。
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// WriteFrame 写一个长度前缀报文（中继链路上用）。
func WriteFrame(w io.Writer, pkt []byte) error {
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(pkt)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(pkt)
	return err
}

// ReadFrame 读一个长度前缀报文。
func ReadFrame(r io.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint16(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// StreamLink 跑在中继 TCP 之上的通道端，接口与 UDPPeer 一致（都满足 Link）。
type StreamLink struct {
	conn    net.Conn
	session [8]byte
	pongCh  chan []byte
	done    chan struct{}
	wmu     sync.Mutex
	once    sync.Once
}

// NewStreamLink 包装一条已建立的中继连接。
func NewStreamLink(conn net.Conn, session [8]byte) *StreamLink {
	return &StreamLink{
		conn:    conn,
		session: session,
		pongCh:  make(chan []byte, 64),
		done:    make(chan struct{}),
	}
}

// Kind 实现 Link。
func (s *StreamLink) Kind() string { return "tcp-relay" }

// Close 关闭连接与读循环。
func (s *StreamLink) Close() error {
	s.once.Do(func() { close(s.done) })
	return s.conn.Close()
}

// Serve 起读循环：把收到的 PING 回成 PONG，把 PONG 交给等回包的人。
func (s *StreamLink) Serve(ctx context.Context) {
	go func() {
		for {
			select {
			case <-s.done:
				return
			case <-ctx.Done():
				return
			default:
			}
			_ = s.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			raw, err := ReadFrame(s.conn)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return // 中继断了，交给上层重连
			}
			pkt, err := Decode(raw)
			if err != nil || pkt.Session != s.session {
				continue
			}
			switch pkt.Type {
			case TypePing:
				s.wmu.Lock()
				_ = WriteFrame(s.conn, Encode(Packet{Type: TypePong, Session: s.session, Payload: pkt.Payload}))
				s.wmu.Unlock()
			case TypePong:
				select {
				case s.pongCh <- pkt.Payload:
				default:
				}
			}
		}
	}()
}

// Ping 实现 Link。
func (s *StreamLink) Ping(seq uint32, timeout time.Duration) (time.Duration, error) {
	start := time.Now()
	body := PingPayload(seq, uint32(start.UnixMilli()))
	s.wmu.Lock()
	err := WriteFrame(s.conn, Encode(Packet{Type: TypePing, Session: s.session, Payload: body}))
	s.wmu.Unlock()
	if err != nil {
		return 0, fmt.Errorf("中继写失败: %w", err)
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case got := <-s.pongCh:
			if gseq, _, ok := ParsePing(got); ok && gseq == seq {
				return time.Since(start), nil
			}
		case <-deadline.C:
			return 0, fmt.Errorf("中继等回包超时（%s）", timeout)
		case <-s.done:
			return 0, fmt.Errorf("中继连接已关闭")
		}
	}
}
