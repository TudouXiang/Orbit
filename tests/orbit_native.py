"""Windows integration test for Orbit's native tray and lazy main window.

python -B tests/orbit_native.py --exe Orbit.exe --desktop Orbit-Desktop.exe --report result.json

Use an interactive Windows session. The tests run private copies with empty
profiles and a random port. ORBIT_DESKTOP_TEST=1 disables global hotkeys.
No screen coordinates, foreground input or user's desktop handles are used.
"""
import argparse
import base64
from contextlib import contextmanager
import ctypes as ct
from ctypes import wintypes as wt
from http.client import HTTPConnection
import json
import os
from pathlib import Path
from queue import Queue
import secrets
import shutil
import socket
import subprocess
from tempfile import TemporaryDirectory
from threading import Thread
import time

kernel = ct.WinDLL('kernel32', use_last_error=True)
user = ct.WinDLL('user32', use_last_error=True)
callback = ct.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
user.EnumWindows.argtypes = [callback, wt.LPARAM]
user.GetWindowThreadProcessId.argtypes = [wt.HWND, ct.POINTER(wt.DWORD)]
user.GetWindowTextW.argtypes = user.GetClassNameW.argtypes = [wt.HWND, wt.LPWSTR, ct.c_int]
user.IsWindowVisible.argtypes = [wt.HWND]
user.PostMessageW.argtypes = [wt.HWND, wt.UINT, wt.WPARAM, wt.LPARAM]
kernel.OpenEventW.argtypes = [wt.DWORD, wt.BOOL, wt.LPCWSTR]
kernel.OpenEventW.restype = wt.HANDLE
kernel.CloseHandle.argtypes = [wt.HANDLE]

RESULTS = []


def check(ok, label):
    if not ok:
        raise AssertionError(label)
    RESULTS.append(dict(name=label, status='passed'))
    print('PASS', label, flush=True)


def wait(predicate, label, timeout=20):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = predicate()
        if value:
            return value
        time.sleep(.09)
    raise TimeoutError(label)


def activation_exists(port):
    handle = kernel.OpenEventW(0x100000, False, rf'Local\Orbit.Native.Activate.{port}')
    if handle:
        kernel.CloseHandle(handle)
        return True
    if ct.get_last_error() != 2:  # ERROR_FILE_NOT_FOUND
        raise ct.WinError(ct.get_last_error())
    return False


def free_port():
    while True:
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
            if port != 9780 and not activation_exists(port):
                return port


def owner(hwnd):
    pid = wt.DWORD()
    user.GetWindowThreadProcessId(hwnd, ct.byref(pid))
    return pid.value


def windows(proc, port, tray=False):
    if proc.poll() is not None:
        raise RuntimeError(f'Desktop exited early ({proc.returncode})')
    found = []

    @callback
    def visit(hwnd, _):
        # Inspect only our own temporary test process, never another Orbit.
        if owner(hwnd) != proc.pid:
            return True
        buf = ct.create_unicode_buffer(256)
        user.GetClassNameW(hwnd, buf, len(buf))
        if (buf.value == f'Orbit.Native.Tray.{port}') != tray or buf.value == '#32770':
            return True
        user.GetWindowTextW(hwnd, buf, len(buf))
        if buf.value == 'Orbit':
            found.append(hwnd)
        return True

    if not user.EnumWindows(visit, 0):
        raise ct.WinError(ct.get_last_error())
    return found


def post(proc, hwnd, message, value=0):
    if proc.poll() is not None or owner(hwnd) != proc.pid:
        raise RuntimeError('Refusing to message a window outside the test process')
    if not user.PostMessageW(hwnd, message, 0, value):
        raise ct.WinError(ct.get_last_error())


def visible(proc, port):
    items = windows(proc, port)
    return items[0] if len(items) == 1 and user.IsWindowVisible(items[0]) else None


def panel(port, auth=None):
    conn = HTTPConnection('127.0.0.1', port, timeout=2)
    try:
        conn.request('GET', '/', headers={'Authorization': auth} if auth else {})
        response = conn.getresponse()
        response.read()
        return response.status
    except OSError:
        return None
    finally:
        conn.close()


@contextmanager
def launch(exe, env, *args):
    proc = subprocess.Popen([str(exe), *args], cwd=exe.parent, env=env,
                            stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, creationflags=subprocess.CREATE_NO_WINDOW)
    try:
        yield proc
    finally:
        proc.stdin.close()
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=10)
        proc.stdout.close()


def status(proc):
    lines = Queue(maxsize=1)
    Thread(target=lambda: lines.put(proc.stdout.readline(4096)), daemon=True).start()
    line = lines.get(timeout=15)
    if not line.endswith(b'\n'):
        raise RuntimeError('No complete desktop initialization report')
    report = json.loads(line)
    if not report.get('ready') or not report.get('tray') or report.get('hotkey') != '':
        raise AssertionError('Expected a ready tray with global keys disabled')
    return report


def exercise(exe, desktop, root):
    port = free_port()
    profile = root / '临时配置 with spaces'
    profile.mkdir()
    config = profile / 'services.json'
    config.write_text('{"services":[]}', encoding='utf-8')
    password = secrets.token_urlsafe(24)
    auth = 'Basic ' + base64.b64encode(f'orbit:{password}'.encode()).decode()
    # Pass only the Windows runtime paths; the Rust client receives no secrets.
    env = {key: os.environ[key] for key in ('SystemRoot', 'WINDIR', 'SystemDrive', 'ProgramFiles',
                                             'ProgramFiles(x86)', 'ProgramData') if key in os.environ}
    env.update(APPDATA=str(profile), LOCALAPPDATA=str(profile), USERPROFILE=str(profile),
               TMP=str(root), TEMP=str(root), ORBIT_DESKTOP_TEST='1')
    args = ['--port', str(port), '--config', str(config)]
    tray_args = ['--tray', *args, '--parent', str(os.getpid())]
    # The real server normally starts its tray only on port 9780. Exercise its
    # exact child protocol manually on a disposable port with private pipes.
    with launch(exe, dict(env, ORBIT_PASSWORD=password), '-no-desktop', *args) as server:
        wait(lambda: server.poll() is not None or panel(port, auth) == 200, 'Orbit startup timeout')
        check(server.poll() is None and panel(port) == 401, '临时配置和独立面板密码生效')
        with launch(desktop, env, *tray_args) as proc:
            check(not status(proc).get('existing'), '独立托盘就绪，全局热键已禁用')
            tray, = wait(lambda: windows(proc, port, tray=True), 'Missing tray window')
            check(not windows(proc, port) and activation_exists(port), '托盘启动时未创建主窗口')
            with launch(desktop, env, *tray_args) as second:
                check(status(second).get('existing') and second.wait(timeout=8) == 0
                      and not windows(proc, port), '重复托盘启动复用原实例且不弹窗')

            for phase in ('首次', '再次'):
                with launch(desktop, env, *args) as second:
                    check(second.wait(timeout=10) == 0, phase + '启动新进程后自动退出')
                main = wait(lambda: visible(proc, port), 'No visible Orbit window')
                check(owner(main) == proc.pid and windows(proc, port, tray=True) == [tray],
                      phase + '唤醒原进程中唯一的 Orbit 主窗口')
                post(proc, main, 0x10)  # WM_CLOSE
                wait(lambda: not windows(proc, port), 'Renderer window was not destroyed')
                check(windows(proc, port, tray=True) == [tray] and panel(port, auth) == 200,
                      phase + '关闭主窗口后释放界面，托盘及服务保留')

            post(proc, tray, 0x8000 + 17, 0x202)  # tray callback, WM_LBUTTONUP
            wait(lambda: visible(proc, port), 'Tray click did not open the renderer')
            proc.stdin.close()
            check(proc.wait(timeout=15) == 0 and not activation_exists(port),
                  '托盘点击可打开界面，父进程管道关闭后整套客户端退出')
        with launch(desktop, env, *tray_args) as proc:
            check(not status(proc).get('existing'), '关闭后可重新获取同端口托盘')
            proc.stdin.close()
            check(proc.wait(timeout=15) == 0 and not activation_exists(port),
                  '纯托盘状态也会跟随父进程退出')
        check(panel(port, auth) == 200 and json.loads(config.read_text(encoding='utf-8'))['services'] == [],
              '测试服务仍可访问，未写入任何服务配置')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--exe', type=Path, required=True, help='Orbit.exe')
    parser.add_argument('--desktop', type=Path, required=True, help='Orbit-Desktop.exe')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    try:
        with TemporaryDirectory(prefix='orbit-native-') as tmp:
            root = Path(tmp)
            exe, desktop = root / 'Orbit.exe', root / 'Orbit-Desktop.exe'
            shutil.copy2(args.exe, exe)
            shutil.copy2(args.desktop, desktop)
            exercise(exe, desktop, root)
    except Exception as exc:
        RESULTS.append(dict(name='Orbit native integration', status='failed', message=str(exc)))
        raise
    finally:
        if args.report:
            args.report.write_text(json.dumps(RESULTS, ensure_ascii=False, indent=2), encoding='utf-8')


if __name__ == '__main__':
    main()
