"""Read-only, cross-device smoke check on the Windows management machine."""
import ipaddress
import json
import re
import subprocess
import sys
import urllib.error
import urllib.request


def find_board(status):
    owner = status["Self"]["UserID"]
    boards = [
        p for p in status["Peer"].values()
        if owner and p.get("UserID") == owner and not p.get("Tags")
        and p.get("HostName", "").lower() == "lubancat"
    ]
    if len(boards) != 1:
        raise ValueError("请确认当前 Tailscale 账号下只有一台名为 lubancat 的设备")
    dns = boards[0]["DNSName"].rstrip(".")
    if not re.fullmatch(r"[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+\.ts\.net", dns):
        raise ValueError("设备域名无效，请核对 MagicDNS")
    addresses = [ipaddress.ip_address(ip) for ip in boards[0]["TailscaleIPs"]]
    if not addresses:
        raise ValueError("未分配 Tailscale 地址")
    return f"https://{dns}:9780", str(addresses[0])


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def check(url):
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
    with client.open(url + "/", timeout=15) as res:
        if res.status != 200 or "WWW-Authenticate" in res.headers:
            raise ValueError("首页未能免登录打开")
        if res.headers.get_content_type() != "text/html" or b"<html" not in res.read(4096).lower():
            raise ValueError("首页未返回 HTML")

    def read(path):
        req = urllib.request.Request(url + "/api/" + path, headers={
            "X-Orbit": "1", "Origin": url,
        })
        with client.open(req, timeout=15) as res:
            if res.status != 200 or "WWW-Authenticate" in res.headers or res.headers.get("X-Orbit-Owner") != "1":
                raise ValueError("未取得本人管理权限")
            return json.load(res)

    state = read("state?fresh=1")
    if state["host"] != "lubancat" or not state["tail"]["online"]:
        raise ValueError("设备或 Tailscale 状态不符")
    if not any(r["remote"] == r["local"] == 9780 and r.get("url", "").rstrip("/") == url
               for r in state["tail"]["routes"]):
        raise ValueError("请核对面板的 Serve 映射")
    if not read("operator")["allowed"]:
        raise ValueError("当前账号无法管理服务")
    print("LubanCat 免登录首页、私网映射及管理权限正常")
    saved = {s["port"] for s in state["config"]["services"]}
    ok = True
    for port in (3430, 3425, 7890):
        ready = port in saved and read(f"ready?port={port}")["ready"]
        print(port, "就绪" if ready else "未收录或未就绪")
        ok = ok and ready
    return 0 if ok else 1


if __name__ == "__main__":
    ip = None
    try:
        raw = subprocess.check_output(["tailscale", "status", "--json"], timeout=15)
        url, ip = find_board(json.loads(raw))
        sys.exit(check(url))
    except urllib.error.HTTPError as exc:
        sys.exit(f"面板响应 HTTP {exc.code}，请核对 Tailscale 账号绑定和转发设置")
    except (subprocess.SubprocessError, OSError) as exc:
        if ip is None:
            sys.exit("无法读取 Tailscale 状态，请确认已安装并登录")
        print(f"连接未完成（{type(exc).__name__}），正在单独检查 Tailscale 链路", flush=True)
        try:
            subprocess.run(["tailscale", "ping", "--c", "2", "--timeout", "5s", ip], timeout=15)
        except (OSError, subprocess.TimeoutExpired):
            print("无法完成 Tailscale 检查")
        sys.exit(2)
    except (KeyError, ValueError) as exc:
        sys.exit(str(exc))
