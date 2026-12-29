package main

// 操作记录（4.0）：这台电脑上做过什么——登录、连通道、看画面、传文件、绑设备、改口令。
//
// 只记"我在这台机器上做过的事"，一条一行 JSON，落在配置目录的 records.jsonl，
// 最多留 500 条，超出就把最老的丢掉。界面上「设备详情 → 操作记录」读的就是它。

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"yunremote/app/internal/core"
)

// opRecord 一条操作记录。
type opRecord struct {
	At     int64  `json:"at"`     // Unix 秒
	Kind   string `json:"kind"`   // 登录 / 通道 / 观看 / 文件 / 绑定 / 改密 / 后台
	Target string `json:"target"` // 设备识别码或账号名
	Name   string `json:"name"`   // 设备名（有的话）
	Result string `json:"result"` // 成功 / 失败
	Note   string `json:"note"`
}

const recordsMax = 500

var recordsMu sync.Mutex

func recordsPath() string {
	d, err := core.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "records.jsonl")
}

// addRecord 追加一条记录；写盘失败不影响主流程。
func (a *App) addRecord(kind, target, name, result, note string) {
	p := recordsPath()
	if p == "" {
		return
	}
	rec := opRecord{At: time.Now().Unix(), Kind: kind, Target: target, Name: name, Result: result, Note: note}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	recordsMu.Lock()
	defer recordsMu.Unlock()
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
	trimRecords(p)
}

// trimRecords 文件太长时保留最后 recordsMax 行（低频操作，直接整读重写即可）。
func trimRecords(p string) {
	f, err := os.Open(p)
	if err != nil {
		return
	}
	var lines [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines = append(lines, append([]byte(nil), sc.Bytes()...))
	}
	_ = f.Close()
	if len(lines) <= recordsMax {
		return
	}
	keep := lines[len(lines)-recordsMax:]
	var buf []byte
	for _, l := range keep {
		buf = append(buf, l...)
		buf = append(buf, '\n')
	}
	_ = os.WriteFile(p, buf, 0o600)
}

// loadRecords 倒序取最近 n 条（新的在前）。
func loadRecords(limit int) []opRecord {
	p := recordsPath()
	if p == "" {
		return []opRecord{}
	}
	if limit <= 0 || limit > recordsMax {
		limit = 100
	}
	recordsMu.Lock()
	defer recordsMu.Unlock()
	f, err := os.Open(p)
	if err != nil {
		return []opRecord{}
	}
	defer f.Close()
	var all []opRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r opRecord
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			all = append(all, r)
		}
	}
	out := []opRecord{}
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, all[i])
	}
	return out
}
