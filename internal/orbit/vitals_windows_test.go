package orbit

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestVitalsWindowsEvents(t *testing.T) {
	const event = `<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><Provider Name="Disk"/><EventID>51</EventID><TimeCreated SystemTime="2026-12-12T10:11:12.1234567Z"/></System><EventData><Data>PRIVATE</Data></EventData><RenderingInfo><Message>磁盘写入失败&#13;&#10;请检查日志</Message></RenderingInfo></Event>`
	payload := `<?xml version="1.0" encoding="UTF-16"?><Events>` + strings.Repeat(event, 18) + `</Events>`
	data := []byte{0xff, 0xfe}
	for _, word := range utf16.Encode([]rune(payload)) {
		data = binary.LittleEndian.AppendUint16(data, word)
	}
	result := collectEvidence(context.Background(), "invalid /not-a-flag", time.Now().Add(-4*time.Minute), func(ctx context.Context, exe string, args ...string) ([]byte, error) {
		if !filepath.IsAbs(exe) || filepath.Base(exe) != "wevtutil.exe" || args[0] != "qe" || args[1] != "System" || !strings.Contains(args[2], "Level=1 or Level=2") || strings.Contains(strings.Join(args, " "), "not-a-flag") {
			t.Fatalf("wrong query: %s %v", exe, args)
		}
		return data, nil
	})
	if len(result) != maxEvidenceLines || !strings.HasSuffix(result[0], "Disk #51 磁盘写入失败 请检查日志") || strings.Contains(result[0], "PRIVATE") {
		t.Fatalf("unexpected records %v", result)
	}
	if _, err := windowsEvidence(data[:len(data)-1]); err == nil {
		t.Fatal("missing truncated UTF-16 error")
	}
	if _, err := windowsEvidence([]byte("<Events>")); err == nil {
		t.Fatal("missing malformed XML error")
	}
	if lines, err := windowsEvidence([]byte("<Events />")); err != nil || len(lines) > 0 {
		t.Fatal("empty event log failed")
	}
}
