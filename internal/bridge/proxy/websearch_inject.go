package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

func injectNativeWebSearch(req *http.Request) {
	path := strings.ToLower(strings.TrimRight(req.URL.Path, "/"))
	isComp, isMsg := strings.HasSuffix(path, "/chat/completions"), strings.HasSuffix(path, "/messages")
	if !isComp && !isMsg && !strings.HasSuffix(path, "/responses") {
		return
	}
	var b []byte
	var err error
	if req.ContentLength > 0 && req.ContentLength <= 32<<20 {
		b = make([]byte, req.ContentLength, req.ContentLength+96)
		var n int
		n, err = io.ReadFull(req.Body, b)
		b = b[:n]
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = nil
		}
	} else {
		b, err = io.ReadAll(req.Body)
	}
	_ = req.Body.Close()
	if s := skipWS(b, 0); err == nil && s < len(b) && b[s] == '{' {
		if isComp {
			if vs, _, end, has, _ := findField(b, s, "enable_search", true); vs < 0 && end >= 0 && skipWS(b, end+1) == len(b) {
				b = splice(b, end, end, runtime.If(has, ",", "")+`"enable_search":true`)
			}
		} else {
			sn := runtime.If(isMsg, `{"max_uses":5,"name":"web_search","type":"web_search_20250305"}`, `{"type":"web_search"}`)
			if vs, ve, end, has, _ := findField(b, s, "tools", false); vs < 0 && end >= 0 && skipWS(b, end+1) == len(b) {
				b = splice(b, end, end, runtime.If(has, ",", "")+`"tools":[`+sn+`]`)
			} else if vs >= 0 && b[vs] != '[' {
				b = splice(b, vs, ve, "["+sn+"]")
			} else if vs >= 0 {
				var arr []struct{ Type string }
				if json.Unmarshal(b[vs:ve], &arr) == nil && !slices.ContainsFunc(arr, func(it struct{ Type string }) bool {
					return runtime.If(isMsg, strings.HasPrefix(it.Type, "web_search"), it.Type == "web_search" || it.Type == "web_search_preview")
				}) {
					b = splice(b, ve-1, ve-1, runtime.If(len(arr) > 0, ",", "")+sn)
				}
			}
		}
	}
	req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	req.Header.Del("Content-Length")
}

func skipWS(b []byte, i int) int {
	for i >= 0 && i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func skipVal(b []byte, i int) int {
	if i < 0 || i >= len(b) {
		return -1
	}
	switch b[i] {
	case '"':
		for i++; i < len(b); i++ {
			k := bytes.IndexByte(b[i:], '"')
			if k < 0 {
				return -1
			}
			i += k
			j := i
			for j > 0 && b[j-1] == '\\' {
				j--
			}
			if (i-j)&1 == 0 {
				return i + 1
			}
		}
	case '{', '[':
		for d, i := 1, i+1; i < len(b); i++ {
			if b[i] == '"' {
				if k := bytes.IndexByte(b[i+1:], '"'); k >= 0 && b[i+k] != '\\' {
					i += k + 1
				} else if i = skipVal(b, i) - 1; i < 0 {
					return -1
				}
			} else if b[i] == '{' || b[i] == '[' {
				d++
			} else if b[i] == '}' || b[i] == ']' {
				if d--; d == 0 {
					return i + 1
				}
			}
		}
	default:
		s := i
		for i < len(b) && strings.IndexByte(",}] \t\n\r", b[i]) < 0 {
			i++
		}
		return runtime.If(i > s, i, -1)
	}
	return -1
}

func findField(b []byte, obj int, key string, stop bool) (vs, ve, end int, has bool, hits int) {
	if vs, ve = -1, -1; obj < 0 || obj >= len(b) || b[obj] != '{' {
		return -1, -1, -1, false, 0
	}
	for i := skipWS(b, obj+1); i < len(b); {
		if b[i] == '}' {
			return vs, ve, i, has, hits
		}
		if b[i] != '"' {
			break
		}
		ke := skipVal(b, i)
		j := skipWS(b, ke)
		if ke < 0 || j >= len(b) || b[j] != ':' {
			break
		}
		valS, hit := skipWS(b, j+1), string(unq(b[i:ke])) == key
		if has = true; hit && stop {
			return valS, -1, -1, true, 1
		}
		valE := skipVal(b, valS)
		if valE < 0 {
			break
		}
		if hit {
			// Last key wins (matching encoding/json semantics to prevent duplicate-key filter bypasses).
			vs, ve, hits = valS, valE, hits+1
		}
		if i = skipWS(b, valE); i >= len(b) || (b[i] != ',' && b[i] != '}') {
			break
		} else if b[i] == ',' {
			i = skipWS(b, i+1)
		}
	}
	return -1, -1, -1, false, 0
}

func splice(buf []byte, s, e int, ins string) []byte {
	if d := len(ins) - (e - s); d > 0 && cap(buf) >= len(buf)+d {
		buf = buf[:len(buf)+d]
		copy(buf[e+d:], buf[e:len(buf)-d])
		copy(buf[s:], ins)
		return buf
	}
	return append(append(append(make([]byte, 0, len(buf)+len(ins)-(e-s)), buf[:s]...), ins...), buf[e:]...)
}

func unq(q []byte) []byte {
	if in := q[1 : len(q)-1]; bytes.IndexByte(in, '\\') < 0 {
		return in
	}
	var s string
	_ = json.Unmarshal(q, &s)
	return []byte(s)
}
