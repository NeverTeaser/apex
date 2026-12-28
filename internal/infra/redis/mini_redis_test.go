package redis

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type miniEntry struct {
	val string
	exp time.Time
}

type miniSubConn struct {
	mu       sync.Mutex
	w        *bufio.Writer
	channels map[string]bool
	patterns map[string]bool
}

func (c *miniSubConn) writeRaw(s string) {
	c.mu.Lock()
	_, _ = c.w.WriteString(s)
	_ = c.w.Flush()
	c.mu.Unlock()
}

func (c *miniSubConn) subCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.channels) + len(c.patterns)
}

type miniStreamEntry struct {
	id     string
	fields []string
}

// miniRedis is a minimal in-process RESP2 TCP server for testing real go-redis/v9 clients
// with zero external dependencies.
type miniRedis struct {
	ln      net.Listener
	mu      sync.Mutex
	kv      map[string]miniEntry
	lists   map[string][]string
	streams map[string][]miniStreamEntry
	subs    map[*miniSubConn]struct{}
	conns   map[net.Conn]struct{}
	seq     int64
	closed  bool
}

func startMiniRedis(t *testing.T) *miniRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen miniRedis: %v", err)
	}
	m := &miniRedis{
		ln:      ln,
		kv:      map[string]miniEntry{},
		lists:   map[string][]string{},
		streams: map[string][]miniStreamEntry{},
		subs:    map[*miniSubConn]struct{}{},
		conns:   map[net.Conn]struct{}{},
	}
	go m.acceptLoop()
	t.Cleanup(m.Close)
	return m
}

func (m *miniRedis) URL() string {
	return "redis://" + m.ln.Addr().String() + "/0"
}

func (m *miniRedis) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	_ = m.ln.Close()
	for c := range m.conns {
		_ = c.Close()
	}
	m.mu.Unlock()
}

func (m *miniRedis) acceptLoop() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			_ = conn.Close()
			return
		}
		m.conns[conn] = struct{}{}
		m.mu.Unlock()
		go m.serveConn(conn)
	}
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, io.EOF
	}
	if line[0] != '*' {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, fmt.Errorf("bad array length: %q", line)
	}
	args := make([]string, 0, n)
	for range n {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if len(hdr) == 0 || hdr[0] != '$' {
			return nil, fmt.Errorf("expected bulk string, got %q", hdr)
		}
		sz, err := strconv.Atoi(hdr[1:])
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}

func respBulk(s string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
}

func respArray(items ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(items))
	for _, it := range items {
		b.WriteString(it)
	}
	return b.String()
}

func (m *miniRedis) serveConn(conn net.Conn) {
	defer func() {
		m.mu.Lock()
		delete(m.conns, conn)
		m.mu.Unlock()
		_ = conn.Close()
	}()
	r := bufio.NewReader(conn)
	sc := &miniSubConn{w: bufio.NewWriter(conn), channels: map[string]bool{}, patterns: map[string]bool{}}
	defer func() {
		m.mu.Lock()
		delete(m.subs, sc)
		m.mu.Unlock()
	}()

	for {
		args, err := readRESPArray(r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		if reply, closeAfter := m.exec(sc, cmd, args[1:]); reply != "" {
			sc.writeRaw(reply)
			if closeAfter {
				return
			}
		} else if closeAfter {
			return
		}
	}
}

func (m *miniRedis) getLocked(key string) (miniEntry, bool) {
	e, ok := m.kv[key]
	if !ok {
		return miniEntry{}, false
	}
	if !e.exp.IsZero() && time.Now().After(e.exp) {
		delete(m.kv, key)
		return miniEntry{}, false
	}
	return e, true
}

func (m *miniRedis) exec(sc *miniSubConn, cmd string, args []string) (string, bool) {
	switch cmd {
	case "HELLO":
		return "-ERR unknown command 'HELLO'\r\n", false
	case "CLIENT", "SELECT":
		return "+OK\r\n", false
	case "QUIT":
		return "+OK\r\n", true
	case "PING":
		if sc.subCount() > 0 {
			return respArray(respBulk("pong"), respBulk("")), false
		}
		if len(args) > 0 {
			return respBulk(args[0]), false
		}
		return "+PONG\r\n", false
	case "SET":
		if len(args) < 2 {
			return "-ERR wrong args\r\n", false
		}
		key, val := args[0], args[1]
		var nx bool
		var ttl time.Duration
		for i := 2; i < len(args); i++ {
			opt := strings.ToUpper(args[i])
			switch opt {
			case "NX":
				nx = true
			case "PX":
				if i+1 < len(args) {
					ms, _ := strconv.ParseInt(args[i+1], 10, 64)
					ttl = time.Duration(ms) * time.Millisecond
					i++
				}
			case "EX":
				if i+1 < len(args) {
					sec, _ := strconv.ParseInt(args[i+1], 10, 64)
					ttl = time.Duration(sec) * time.Second
					i++
				}
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if nx {
			if _, ok := m.getLocked(key); ok {
				return "$-1\r\n", false
			}
		}
		var exp time.Time
		if ttl > 0 {
			exp = time.Now().Add(ttl)
		}
		m.kv[key] = miniEntry{val: val, exp: exp}
		return "+OK\r\n", false
	case "GET":
		if len(args) < 1 {
			return "-ERR wrong args\r\n", false
		}
		m.mu.Lock()
		e, ok := m.getLocked(args[0])
		m.mu.Unlock()
		if !ok {
			return "$-1\r\n", false
		}
		return respBulk(e.val), false
	case "DEL":
		m.mu.Lock()
		n := 0
		for _, k := range args {
			if _, ok := m.kv[k]; ok {
				delete(m.kv, k)
				n++
			}
			if _, ok := m.lists[k]; ok {
				delete(m.lists, k)
				n++
			}
		}
		m.mu.Unlock()
		return fmt.Sprintf(":%d\r\n", n), false
	case "EXPIRE", "PEXPIRE":
		if len(args) < 2 {
			return ":0\r\n", false
		}
		dur, _ := strconv.ParseInt(args[1], 10, 64)
		unit := time.Second
		if cmd == "PEXPIRE" {
			unit = time.Millisecond
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if e, ok := m.getLocked(args[0]); ok {
			e.exp = time.Now().Add(time.Duration(dur) * unit)
			m.kv[args[0]] = e
			return ":1\r\n", false
		}
		if _, ok := m.streams[args[0]]; ok {
			return ":1\r\n", false
		}
		return ":0\r\n", false
	case "EVALSHA":
		return "-NOSCRIPT No matching script. Please use EVAL.\r\n", false
	case "EVAL":
		if len(args) < 4 {
			return ":0\r\n", false
		}
		script, key, tok := args[0], args[2], args[3]
		m.mu.Lock()
		defer m.mu.Unlock()
		e, ok := m.getLocked(key)
		if !ok || e.val != tok {
			return ":0\r\n", false
		}
		if strings.Contains(script, "DEL") {
			delete(m.kv, key)
			return ":1\r\n", false
		}
		if strings.Contains(script, "PEXPIRE") && len(args) >= 5 {
			ms, _ := strconv.ParseInt(args[4], 10, 64)
			e.exp = time.Now().Add(time.Duration(ms) * time.Millisecond)
			m.kv[key] = e
			return ":1\r\n", false
		}
		return ":0\r\n", false
	case "RPUSH":
		if len(args) < 2 {
			return "-ERR wrong args\r\n", false
		}
		m.mu.Lock()
		m.lists[args[0]] = append(m.lists[args[0]], args[1:]...)
		n := len(m.lists[args[0]])
		m.mu.Unlock()
		return fmt.Sprintf(":%d\r\n", n), false
	case "LPOP":
		if len(args) < 1 {
			return "$-1\r\n", false
		}
		m.mu.Lock()
		lst := m.lists[args[0]]
		if len(lst) == 0 {
			m.mu.Unlock()
			return "$-1\r\n", false
		}
		v := lst[0]
		if len(lst) == 1 {
			delete(m.lists, args[0])
		} else {
			m.lists[args[0]] = lst[1:]
		}
		m.mu.Unlock()
		return respBulk(v), false
	case "LLEN":
		if len(args) < 1 {
			return ":0\r\n", false
		}
		m.mu.Lock()
		n := len(m.lists[args[0]])
		m.mu.Unlock()
		return fmt.Sprintf(":%d\r\n", n), false
	case "XADD":
		if len(args) < 2 {
			return "-ERR wrong args\r\n", false
		}
		key := args[0]
		idx := 1
		// Skip optional MAXLEN [~] <count>
		for idx < len(args) && strings.EqualFold(args[idx], "MAXLEN") {
			idx++
			if idx < len(args) && (args[idx] == "~" || args[idx] == "=") {
				idx++
			}
			idx++
		}
		id := "*"
		if idx < len(args) {
			id = args[idx]
			idx++
		}
		fields := append([]string(nil), args[idx:]...)
		m.mu.Lock()
		m.seq++
		if id == "*" {
			id = fmt.Sprintf("%d-%d", time.Now().UnixMilli(), m.seq)
		}
		m.streams[key] = append(m.streams[key], miniStreamEntry{id: id, fields: fields})
		m.mu.Unlock()
		return respBulk(id), false
	case "XRANGE":
		if len(args) < 3 {
			return "-ERR wrong args\r\n", false
		}
		key := args[0]
		limit := 0
		for i := 3; i+1 < len(args); i++ {
			if strings.EqualFold(args[i], "COUNT") {
				limit, _ = strconv.Atoi(args[i+1])
				break
			}
		}
		m.mu.Lock()
		entries := append([]miniStreamEntry(nil), m.streams[key]...)
		m.mu.Unlock()
		if limit > 0 && len(entries) > limit {
			entries = entries[:limit]
		}
		items := make([]string, 0, len(entries))
		for _, e := range entries {
			fItems := make([]string, 0, len(e.fields))
			for _, f := range e.fields {
				fItems = append(fItems, respBulk(f))
			}
			items = append(items, respArray(respBulk(e.id), respArray(fItems...)))
		}
		return respArray(items...), false
	case "SUBSCRIBE":
		m.mu.Lock()
		m.subs[sc] = struct{}{}
		m.mu.Unlock()
		var out strings.Builder
		sc.mu.Lock()
		for _, ch := range args {
			sc.channels[ch] = true
			out.WriteString(respArray(respBulk("subscribe"), respBulk(ch), fmt.Sprintf(":%d\r\n", len(sc.channels)+len(sc.patterns))))
		}
		sc.mu.Unlock()
		return out.String(), false
	case "UNSUBSCRIBE":
		var out strings.Builder
		sc.mu.Lock()
		targets := args
		if len(targets) == 0 {
			for ch := range sc.channels {
				targets = append(targets, ch)
			}
		}
		for _, ch := range targets {
			delete(sc.channels, ch)
			out.WriteString(respArray(respBulk("unsubscribe"), respBulk(ch), fmt.Sprintf(":%d\r\n", len(sc.channels)+len(sc.patterns))))
		}
		sc.mu.Unlock()
		return out.String(), false
	case "PSUBSCRIBE":
		m.mu.Lock()
		m.subs[sc] = struct{}{}
		m.mu.Unlock()
		var out strings.Builder
		sc.mu.Lock()
		for _, pat := range args {
			sc.patterns[pat] = true
			out.WriteString(respArray(respBulk("psubscribe"), respBulk(pat), fmt.Sprintf(":%d\r\n", len(sc.channels)+len(sc.patterns))))
		}
		sc.mu.Unlock()
		return out.String(), false
	case "PUNSUBSCRIBE":
		var out strings.Builder
		sc.mu.Lock()
		targets := args
		if len(targets) == 0 {
			for pat := range sc.patterns {
				targets = append(targets, pat)
			}
		}
		for _, pat := range targets {
			delete(sc.patterns, pat)
			out.WriteString(respArray(respBulk("punsubscribe"), respBulk(pat), fmt.Sprintf(":%d\r\n", len(sc.channels)+len(sc.patterns))))
		}
		sc.mu.Unlock()
		return out.String(), false
	case "PUBLISH":
		if len(args) < 2 {
			return ":0\r\n", false
		}
		ch, payload := args[0], args[1]
		m.mu.Lock()
		subs := make([]*miniSubConn, 0, len(m.subs))
		for s := range m.subs {
			subs = append(subs, s)
		}
		m.mu.Unlock()
		delivered := 0
		for _, s := range subs {
			s.mu.Lock()
			exact := s.channels[ch]
			var matchedPats []string
			for pat := range s.patterns {
				if ok, _ := path.Match(pat, ch); ok {
					matchedPats = append(matchedPats, pat)
				}
			}
			s.mu.Unlock()
			if exact {
				s.writeRaw(respArray(respBulk("message"), respBulk(ch), respBulk(payload)))
				delivered++
			}
			for _, pat := range matchedPats {
				s.writeRaw(respArray(respBulk("pmessage"), respBulk(pat), respBulk(ch), respBulk(payload)))
				delivered++
			}
		}
		return fmt.Sprintf(":%d\r\n", delivered), false
	default:
		return fmt.Sprintf("-ERR unsupported command %q\r\n", cmd), false
	}
}
