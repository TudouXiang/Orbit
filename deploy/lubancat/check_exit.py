"""Read-only client checks. Run after selecting LubanCat as the Tailscale exit."""
import ipaddress
import json
import socket
import subprocess
import sys
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor

from check import NoRedirect, check_home, find_board


class NotReady(Exception):
    """Only fixed, non-sensitive messages may be printed."""


def selected_board(status):
    if status.get("BackendState") != "Running" or not status["Self"].get("Online"):
        raise NotReady("当前设备未连接 Tailscale")
    try:
        url, _ = find_board(status)
    except (ValueError, KeyError, TypeError):
        raise NotReady("无法确认同一账号下唯一的 LubanCat 设备") from None
    root = url.rsplit(":", 1)[0]
    selected = [p for p in status["Peer"].values() if p.get("ExitNode")]
    if len(selected) != 1 or "https://" + selected[0].get("DNSName", "").rstrip(".") != root:
        raise NotReady("当前客户端尚未使用 LubanCat 出口")
    peer = selected[0]
    if not peer.get("Online") or not peer.get("ExitNodeOption"):
        raise NotReady("LubanCat 离线或尚未获准提供出口")
    if not {"0.0.0.0/0", "::/0"}.issubset(peer.get("AllowedIPs") or []):
        raise NotReady("LubanCat 缺少 IPv4 或 IPv6 默认路由")
    chosen = status.get("ExitNodeStatus") or {}
    if chosen.get("Online") is False or chosen.get("ID", peer.get("ID")) != peer.get("ID"):
        raise NotReady("当前出口状态与 LubanCat 不符")
    return root


def current_exit():
    raw = subprocess.check_output(["tailscale", "status", "--json"],
                                  stderr=subprocess.DEVNULL, timeout=10)
    return selected_board(json.loads(raw))


def client():
    # Skip environment and OS HTTP proxies. Keep normal TLS verification.
    return urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


def public_dns():
    records = socket.getaddrinfo("www.microsoft.com", 443, type=socket.SOCK_STREAM)
    return any(ipaddress.ip_address(addr[0]).is_global for *_, addr in records)


def https(url):
    with client().open(url, timeout=10) as response:
        return response.status == 204 and not response.read(1)


def probe(item):
    label, action = item
    try:
        return label, "通过" if action() else "返回内容异常"
    except urllib.error.HTTPError as exc:
        return label, f"HTTP {exc.code}"
    except (OSError, ValueError, KeyError, TypeError):
        return label, "未通过"


def main():
    root = current_exit()
    print("已选本人设备 LubanCat，IPv4 和 IPv6 默认路由均已发布")

    def orbit():
        check_home(client(), root)
        return True

    checks = [
        ("Orbit 默认 HTTPS 首页与管理权限", orbit),
        ("系统 DNS 解析公网域名", public_dns),
        ("Cloudflare HTTPS", lambda: https("https://cp.cloudflare.com/generate_204")),
        ("Google HTTPS", lambda: https("https://www.gstatic.com/generate_204")),
    ]
    with ThreadPoolExecutor(max_workers=len(checks)) as pool:
        results = list(pool.map(probe, checks))
    if current_exit() != root:
        raise NotReady("检查期间出口设备已变化，请重新检查")
    for name, result in results:
        print(name, result)
    print("以上检查仅验证客户端连通性。请结合板端透明转发计数和 SmartClash 连接记录确认分流路径。")
    return 0 if all(result == "通过" for _, result in results) else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except NotReady as exc:
        sys.exit(str(exc))
    except Exception:
        # Never include raw CLI, URL or DNS exceptions in shared diagnostics.
        sys.exit("检查未完成，请确认 Tailscale 状态和网络连接")
