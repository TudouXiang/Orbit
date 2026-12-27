package orbit

import (
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestMagpieLinuxProxyBoundary(t *testing.T) {
	tr := &http.Transport{}
	if magpieGatewayKey(Mount{Local: 3430, Remote: 8443}, tr) != nil || tr.DialContext != nil {
		t.Fatal("legacy entry must not gain access to Linux WebKey")
	}
	if magpieGatewayKey(Mount{Local: 3430, Remote: 3430}, tr) == nil || tr.DialContext == nil {
		t.Fatal("Magpie gateway must verify the socket owner")
	}
	for _, key := range []string{"", strings.Repeat("a", 15), strings.Repeat("b", 4097), "alpha-test-key-1234\n", "alpha-test-key-1234!", "alpha-test-key-1234中"} {
		if err := setMagpieWebKey(key); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	for _, key := range []string{"Only-a_test.~123", strings.Repeat("z", 4096)} {
		if !validMagpieKey(key) {
			t.Fatal("rejected supported key")
		}
	}
}

func TestMagpieCredentialCoalesces(t *testing.T) {
	var cache magpieCredential
	calls := 0
	fetch := func() (string, error) { calls++; return "fixture-credential", nil }
	for range 10 {
		if k, err := cache.get(fetch); err != nil || k != "fixture-credential" {
			t.Fatal("unable to read credential")
		}
	}
	if calls != 1 {
		t.Fatal("helper ran for each static asset")
	}
	var invalid magpieCredential
	if k, err := invalid.get(func() (string, error) { return "bad", nil }); k != "" || err == nil {
		t.Fatal("invalid helper reply accepted")
	}
}

// Load the installed helper's source without running its privileged entry point.
// Replace the directory and systemd boundary before exercising any action.
func TestMagpieLinuxHelper(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	if _, err := exec.LookPath(python); err != nil {
		t.Skip("Python 3 not installed")
	}
	cmd := exec.Command(python, "-IS", "-c", magpieLinuxFixture)
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper fixture: %v\n%s", err, out)
	}
}

const magpieLinuxFixture = `
import os, sys, types, tempfile, stat
if sys.platform == "win32":
    sys.modules["fcntl"] = types.ModuleType("fcntl")
    os.O_DIRECTORY = os.O_NOFOLLOW = 0
helper = {"__name__":"test"}
with open("deploy/lubancat/orbit-magpie-key", "rb") as f:
    exec(compile(f.read(), f.name, "exec"), helper)
handle = helper["handle"]
def rejected(call):
    try: call()
    except (ValueError, TypeError, AttributeError, OSError): return
    raise AssertionError("invalid input accepted")
helper["open_directory"] = lambda: sys.exit("unexpected directory access")
for key in ["","x"*15,"x"*4097,"x"*32+"\n","x"*32+";","x"*32+"中", None]:
    rejected(lambda: handle({"action":"set","key":key}))
for request in [{"action":"read"}, {"action":"status","path":"other"},
                {"action":"set","key":"x"*32,"systemctl":"ignored"}]:
    rejected(lambda: handle(request))

old = b"MAGPIE_WEB_KEY=" + b"a"*64 + b"\n"
new = b"MAGPIE_WEB_KEY=" + b"b"*32 + b"\n"
state = "active"
def show(*args,timeout):
    assert args == ("show","--property=ActiveState,User,EnvironmentFiles")
    return "ActiveState="+state+"\nUser="+user+"\nEnvironmentFiles=/etc/magpie/web.env (ignore_errors=no)\n"
helper["systemctl"] = show
user="untrusted"
rejected(helper["unit_state"])
user="magpie"
assert helper["unit_state"]() == "active"
helper["ready"] = lambda: state == "active"
def restart(recover=False):
    starts.append(recover)
    if len(starts)<=fail: raise TimeoutError()
helper["restart"]=restart
def replace(folder,before,after):
    global data
    assert data == before
    data=after
read_file,replace_file=helper["read_file"],helper["replace_file"]
helper["open_directory"]=lambda: os.open(os.devnull, os.O_RDONLY)
helper["read_file"]=lambda folder:data
helper["replace_file"]=replace
data=old
os.environ["SUDO_USER"]="other"
rejected(helper["gateway_key"])
os.environ["SUDO_USER"]="orbit"
assert helper["gateway_key"]()==b"a"*64
state="inactive"
rejected(helper["gateway_key"])
for state,fail,expected,calls,result in [
    ("inactive",0,new,[],{"ok":True}),
    ("failed",0,new,[],{"ok":True}),
    ("active",0,new,[False],{"ok":True}),
    ("active",1,old,[False,True],{"error":"restored"}),
    ("active",2,old,[False,True],{"error":"manual"})]:
    data,starts=old,[]
    assert handle({"action":"status"})=={"ok":True,"configured":True,"ready":state=="active"}
    assert handle({"action":"set","key":"a"*64})=={"ok":True}
    assert handle({"action":"set","key":"b"*32})==result
    assert data==expected and starts==calls
state="activating"
rejected(lambda:handle({"action":"set","key":"b"*32}))
assert data==old

# Test the actual no-follow, mode, link count and atomic replacement code on
# Linux. Emulate only uid/gid checks for non-root test runners.
if sys.platform=="linux":
    helper["read_file"]=read_file
    if os.getuid()!=0 or os.getgid()!=0:
        def check(info, mode):
            if info.st_mode!=mode: raise ValueError()
        helper["check"]=check
        os.fchown=lambda *args: None
    with tempfile.TemporaryDirectory() as root:
        folder=os.open(root,os.O_DIRECTORY)
        path=os.path.join(root,"web.env")
        with open(path,"wb") as f: f.write(old)
        os.chmod(path,0o600)
        replace_file(folder,old,new)
        assert read_file(folder)==new and os.stat(path).st_mode==stat.S_IFREG|0o600
        rejected(lambda: replace_file(folder,old,new))
        os.link(path,path+".link")
        rejected(lambda:read_file(folder))
        os.unlink(path+".link")
        os.chmod(path,0o644)
        rejected(lambda:read_file(folder))
        os.chmod(path,0o600)
        with open(path,"ab") as f: f.write(old)
        rejected(lambda:read_file(folder))
        os.rename(path,path+".real")
        os.symlink(path+".real",path)
        rejected(lambda:read_file(folder))
        os.close(folder)
`
