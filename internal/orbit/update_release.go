package orbit

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// All paths and executable names are chosen locally. No HTTP field is used as
// a filename, URL, command line, or source of executable bytes.
type releaseLayout struct {
	live, root, artifact string
}

func localRelease() (releaseLayout, error) {
	live, err := os.Executable()
	if err != nil {
		return releaseLayout{}, err
	}
	return releaseLayout{live, filepath.Join(filepath.Dir(live), "updates"), releaseArtifact()}, nil
}

func releaseArtifact() string {
	if runtime.GOOS == "windows" {
		return "Orbit-windows-amd64.exe"
	}
	return "orbit-linux-arm64"
}

func trustedPath(path string, dir bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.IsDir() != dir || !dir && !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 || !updateOwner(st) {
		return errors.New("更新目录或文件不受信任，请检查所有者、写权限和链接")
	}
	return nil
}

func readManifest(dir, file string) (string, error) {
	path := filepath.Join(dir, "SHA256SUMS")
	if err := trustedPath(path, false); err != nil {
		return "", errors.New("缺少可信的 SHA256SUMS")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return "", errors.New("校验清单过大或不可读")
	}
	var hash string
	for _, line := range strings.Split(string(data), "\n") {
		v := strings.Fields(line)
		if len(v) != 2 || strings.TrimPrefix(v[1], "*") != file {
			continue
		}
		if _, err := hex.DecodeString(v[0]); err != nil || len(v[0]) != 64 || hash != "" {
			return "", errors.New("SHA256SUMS 校验项错误或重复")
		}
		hash = strings.ToLower(v[0])
	}
	if hash == "" {
		return "", errors.New("SHA256SUMS 没有此平台的文件")
	}
	return hash, nil
}

const maxUpdateBytes = 192 << 20

func digestRelease(path string, dst io.Writer) (string, error) {
	if err := trustedPath(path, false); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(f, maxUpdateBytes+1))
	if err != nil {
		return "", err
	}
	if n == 0 || n > maxUpdateBytes {
		return "", errors.New("更新文件为空或超过 192 MiB")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func orbitExecutable(path string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil || info.Path != "orbit" || info.Main.Path != "orbit" {
		return errors.New("不是 Orbit 可执行文件")
	}
	settings := map[string]string{}
	for _, v := range info.Settings {
		settings[v.Key] = v.Value
	}
	if settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH || settings["-buildmode"] != "exe" {
		return errors.New("更新文件与当前系统或处理器不匹配")
	}
	return nil
}

func (l releaseLayout) source(op string) (dir string, err error) {
	switch op {
	case "install":
		dir = filepath.Join(l.root, "incoming")
	case "rollback":
		dir = filepath.Join(l.root, "previous")
	default:
		return "", errors.New("未知的版本操作")
	}
	if err = trustedPath(l.root, true); err == nil {
		err = trustedPath(dir, true)
	}
	return
}

func (l releaseLayout) inspect(op string) (string, error) {
	dir, err := l.source(op)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, l.artifact)
	if err = trustedPath(path, false); err != nil {
		return "", err
	}
	hash, err := readManifest(dir, l.artifact)
	if err != nil {
		return "", err
	}
	actual, err := digestRelease(path, io.Discard)
	if err != nil {
		return "", err
	}
	if actual != hash {
		return "", errors.New("SHA-256 校验失败")
	}
	return hash, orbitExecutable(path)
}

// Copy before swapping. The digest is computed over exactly the bytes written
// to the private staging file, including when a package was replaced mid-read.
func stageRelease(src, dir, want string) (path, hash string, err error) {
	f, err := os.CreateTemp(dir, ".orbit-stage-")
	if err != nil {
		return "", "", err
	}
	path = f.Name()
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	hash, err = digestRelease(src, f)
	if err == nil && want != "" && hash != want {
		err = errors.New("更新包已更改，请刷新后重新确认")
	}
	if err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return path, hash, err
}

type releaseDriver struct {
	stop  func() error
	start func() error
}

var restoredRelease = errors.New("新版本未通过启动检查，已自动恢复原版本")

// Until a replacement passes the readiness check the previous slot is kept
// intact. The live executable is never opened for in-place writes.
func (l releaseLayout) apply(cmd updateCommand, driver releaseDriver) error {
	dir, err := l.source(cmd.Op)
	if err != nil {
		return err
	}
	want, err := readManifest(dir, l.artifact)
	if err != nil || want != cmd.SHA {
		return errors.New("更新清单已改变")
	}
	next, _, err := stageRelease(filepath.Join(dir, l.artifact), filepath.Dir(l.live), want)
	if err != nil {
		return err
	}
	defer os.Remove(next)
	if err = orbitExecutable(next); err != nil {
		return err
	}
	prev := filepath.Join(l.root, "previous")
	if err = os.Mkdir(prev, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	if err = trustedPath(prev, true); err != nil {
		return err
	}
	backup, old, err := stageRelease(l.live, prev, "")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(backup)
		}
	}()
	if old == want {
		return errors.New("已经是当前版本")
	}
	if err = driver.stop(); err != nil {
		return fmt.Errorf("无法停止原版本：%w", err)
	}
	if err = os.Rename(next, l.live); err != nil {
		if restart := driver.start(); restart != nil {
			return fmt.Errorf("未能替换程序，原版本启动失败：%w", restart)
		}
		return fmt.Errorf("未能替换程序，原版本已重新启动：%w", err)
	}
	keep = true
	if err = driver.start(); err != nil {
		if stopErr := driver.stop(); stopErr != nil {
			return fmt.Errorf("新程序未就绪，停止失败，备份保留于 %s：%w", backup, stopErr)
		}
		if err = os.Rename(backup, l.live); err != nil {
			return fmt.Errorf("无法还原程序，请使用备份 %s：%w", backup, err)
		}
		if err = driver.start(); err != nil {
			return fmt.Errorf("已还原原文件，重启失败：%w", err)
		}
		return restoredRelease
	}
	if err = os.Rename(backup, filepath.Join(prev, l.artifact)); err != nil {
		return fmt.Errorf("新版已启动，备份保留于 %s：%w", backup, err)
	}
	// Replace the checksum file atomically rather than following an existing link.
	mf, err := os.CreateTemp(prev, ".orbit-manifest-")
	if err != nil {
		return err
	}
	defer os.Remove(mf.Name())
	_, err = fmt.Fprintf(mf, "%s  %s\n", old, l.artifact)
	if err == nil {
		err = mf.Chmod(0644)
	}
	if err == nil {
		err = mf.Sync()
	}
	if closeErr := mf.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(mf.Name(), filepath.Join(prev, "SHA256SUMS"))
}

// Use loopback only, ignore proxy settings and never follow redirects. A
// login-protected installation presents the normal Orbit Basic challenge.
func awaitOrbit(port int, alive func() bool) error {
	client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	deadline := time.Now().Add(25 * time.Second)
	passed := 0
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if !alive() {
			return errors.New("进程已退出")
		}
		res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
		if err != nil {
			passed = 0
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
		res.Body.Close()
		if res.StatusCode == 200 && strings.Contains(string(b), "<title>Orbit") || res.StatusCode == 401 && strings.HasPrefix(res.Header.Get("WWW-Authenticate"), `Basic realm="Orbit"`) {
			passed++
			if passed >= 4 && alive() {
				return nil
			}
		} else {
			passed = 0
		}
	}
	return errors.New("Orbit 未在限定时间内就绪")
}
