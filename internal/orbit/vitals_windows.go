package orbit

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Use the native system directory, including for wevtutil.exe. No shell,
// external storage enumeration or probing of sleeping drives.
func vitalSystemDir() string {
	var dir [syscall.MAX_PATH]uint16
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return ""
	}
	return syscall.UTF16ToString(dir[:n])
}

func collectVitals(ctx context.Context) [][2]string {
	var rows [][2]string
	version := "无法读取"
	var v [71]uint32 // RTL_OSVERSIONINFOEXW
	v[0] = uint32(unsafe.Sizeof(v))
	if code, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&v))); code == 0 {
		version = fmt.Sprintf("NT %d.%d.%d · %s", v[1], v[2], v[3], runtime.GOARCH)
	}
	rows = append(rows, [2]string{"系统内核", version})
	var mem [8]uint64 // MEMORYSTATUSEX
	mem[0] = uint64(unsafe.Sizeof(mem))
	if ok, _, _ := getMemory.Call(uintptr(unsafe.Pointer(&mem))); ok == 0 {
		mem[1] = 0
	}
	rows = append(rows, [2]string{"物理内存", vitalBytes(mem[2], mem[1])})
	if ctx.Err() != nil {
		return rows
	}
	if drive := filepath.VolumeName(vitalSystemDir()); len(drive) == 2 {
		path, _ := syscall.UTF16PtrFromString(drive + "\\")
		var available, total uint64
		if ok, _, _ := getDiskFree.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&available)), uintptr(unsafe.Pointer(&total)), 0); ok == 0 {
			total = 0
		}
		rows = append(rows, [2]string{"系统盘 " + drive, vitalBytes(available, total)})
		var flags uint32
		var fs [64]uint16
		if ok, _, _ := kernel.NewProc("GetVolumeInformationW").Call(uintptr(unsafe.Pointer(path)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs))); ok != 0 {
			kind := syscall.UTF16ToString(fs[:])
			if flags&0x80000 != 0 {
				kind += " · 只读"
			} // FILE_READ_ONLY_VOLUME
			rows = append(rows, [2]string{"文件系统", kind})
		}
	} else {
		rows = append(rows, [2]string{"系统盘", "无法读取"})
	}
	var p [12]byte // SYSTEM_POWER_STATUS
	if ok, _, _ := kernel.NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&p[0]))); ok != 0 && p[0] <= 1 {
		source := "电池供电"
		if p[0] == 1 {
			source = "已接电源"
		}
		if p[1]&128 == 0 && p[2] <= 100 {
			source += fmt.Sprintf(" · 电量 %d%%", p[2])
		}
		rows = append(rows, [2]string{"供电", source})
	}
	return rows
}

func collectEvidence(ctx context.Context, _ string, since time.Time, run evidenceRead) []string {
	dir := vitalSystemDir()
	if dir == "" {
		return []string{"无法定位系统事件读取工具"}
	}
	window := max(1, time.Since(since).Milliseconds())
	query := "/q:*[System[(Level=1 or Level=2) and TimeCreated[timediff(@SystemTime) <= " + strconv.FormatInt(window, 10) + "]]]"
	data, err := run(ctx, filepath.Join(dir, "wevtutil.exe"), "qe", "System", query, "/rd:true", "/c:12", "/f:RenderedXml", "/e:Events", "/uni:true")
	if err != nil {
		return []string{"无法读取 Windows 系统事件，请检查日志权限或记录大小"}
	}
	lines, err := windowsEvidence(data)
	if err != nil {
		return []string{"无法解析 Windows 系统事件"}
	}
	return lines
}

func windowsEvidence(data []byte) ([]string, error) {
	// /uni:true normally emits little-endian UTF-16 with a BOM.
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || len(data) > 1 && data[1] == 0 {
		if len(data)%2 != 0 {
			return nil, errors.New("不完整的事件记录")
		}
		data = bytes.TrimPrefix(data, []byte{0xff, 0xfe})
		words := make([]uint16, len(data)/2)
		for i := range words {
			words[i] = binary.LittleEndian.Uint16(data[i*2:])
		}
		data = []byte(string(utf16.Decode(words)))
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	if len(data) == 0 {
		return nil, nil
	}
	var records struct {
		XMLName xml.Name `xml:"Events"`
		Events  []struct {
			Provider struct {
				Name string `xml:"Name,attr"`
			} `xml:"System>Provider"`
			ID      int `xml:"System>EventID"`
			Created struct {
				At string `xml:"SystemTime,attr"`
			} `xml:"System>TimeCreated"`
			Message string `xml:"RenderingInfo>Message"`
		} `xml:"Event"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = func(name string, r io.Reader) (io.Reader, error) {
		if strings.EqualFold(name, "utf-16") || strings.EqualFold(name, "utf-16le") {
			return r, nil
		}
		return nil, errors.New("事件编码无效")
	}
	if err := decoder.Decode(&records); err != nil {
		return nil, err
	}
	var lines []string
	for _, event := range records.Events {
		if len(lines) >= maxEvidenceLines {
			break
		}
		prefix := fmt.Sprintf("%s #%d", event.Provider.Name, event.ID)
		if at, err := time.Parse(time.RFC3339Nano, event.Created.At); err == nil {
			prefix = at.Local().Format("15:04:05 ") + prefix
		}
		lines = append(lines, evidenceLine(prefix+" "+event.Message))
	}
	return lines, nil
}
