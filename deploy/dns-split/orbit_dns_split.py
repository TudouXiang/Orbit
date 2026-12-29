#!/usr/bin/env python3
"""Generate and validate an isolated OxiDNS + Mihomo DNS split pilot.

This tool is intentionally offline.  It never opens sockets, changes routes, or
modifies an existing Orbit installation.  The generated files are inputs for a
separately installed OxiDNS v1.7.1 process and a human-reviewed Mihomo change.
"""

from __future__ import annotations

import argparse
import hashlib
import ipaddress
import json
import os
import re
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable


TOOL_VERSION = "1.0.0"
OXIDNS_VERSION = "v1.7.1"
SCHEMA_VERSION = 1
MAX_DOMAINS_PER_LIST = 128
MAX_TOTAL_DOMAINS = 128
MAX_DOMAIN_LENGTH = 253
MAX_LABEL_LENGTH = 63
DEFAULT_LISTEN = "127.0.0.1:15353"
DEFAULT_MIHOMO_DNS = "127.0.0.1:1053"
DEFAULT_REAL_DNS = "192.0.2.53:53"
DEFAULT_PRIVATE_DNS = "refused"
DEFAULT_CACHE_SIZE = 2048
DEFAULT_TIMEOUT_MS = 1500
MAX_TIMEOUT_MS = 5000


# Always resolved locally or refused.  A gateway suffix may never overlap any
# of these names, including when a user supplies a narrower child suffix.
BUILTIN_PROTECTED_SUFFIXES: tuple[str, ...] = (
    "localhost",
    "local",
    "localdomain",
    "lan",
    "home",
    "home.arpa",
    "internal",
    "intranet",
    "corp",
    "private",
    "invalid",
    "test",
    "example",
    "onion",
    "arpa",
    "ts.net",
    "tailscale.net",
    "tailscale.com",
    "tailscale.io",
    "tailscale",
)


class PolicyError(ValueError):
    """A user-facing validation error with a stable machine-readable code."""

    def __init__(self, code: str, message: str, field: str | None = None) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.field = field

    def as_dict(self) -> dict[str, Any]:
        result: dict[str, Any] = {"code": self.code, "message": self.message}
        if self.field is not None:
            result["field"] = self.field
        return result


@dataclass(frozen=True)
class Upstream:
    """A single, deterministic DNS upstream (never a concurrent fan-out)."""

    addr: str
    host: str
    port: int
    display: str


@dataclass(frozen=True)
class Policy:
    version: int
    gateway_domains: tuple[str, ...]
    private_domains: tuple[str, ...]
    listen_host: str
    listen_port: int
    mihomo_dns: Upstream
    real_dns: Upstream
    private_dns: str
    cache_size: int
    timeout_ms: int
    exit_listen_host: str | None = None
    exit_listen_port: int | None = None

    @property
    def listen(self) -> str:
        return format_host_port(self.listen_host, self.listen_port)

    @property
    def exit_listen(self) -> str | None:
        if self.exit_listen_host is None or self.exit_listen_port is None:
            return None
        return format_host_port(self.exit_listen_host, self.exit_listen_port)


def _is_loopback_host(host: str) -> bool:
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def _format_host_for_url(host: str) -> str:
    return f"[{host}]" if ":" in host else host


def format_host_port(host: str, port: int) -> str:
    return f"{_format_host_for_url(host)}:{port}"


def _parse_port(value: Any, field: str, *, allow_zero: bool = False) -> int:
    if isinstance(value, bool) or not isinstance(value, int):
        raise PolicyError("INVALID_PORT", f"{field} must be an integer port", field)
    minimum = 0 if allow_zero else 1
    if value < minimum or value > 65535:
        raise PolicyError("INVALID_PORT", f"{field} must be between {minimum} and 65535", field)
    return value


def _parse_host_port(
    raw: Any,
    field: str,
    *,
    loopback_only: bool,
    allow_port_zero: bool = False,
) -> tuple[str, int]:
    if not isinstance(raw, str):
        raise PolicyError("INVALID_ADDRESS", f"{field} must be a host:port string", field)
    text = raw.strip()
    if not text or any(ch.isspace() or ord(ch) < 32 for ch in text):
        raise PolicyError("INVALID_ADDRESS", f"{field} contains whitespace or control characters", field)
    if "://" in text or "/" in text or "@" in text:
        raise PolicyError("INVALID_ADDRESS", f"{field} must be a literal IP and port, without URL components", field)

    host: str
    port_text: str
    if text.startswith("["):
        end = text.find("]")
        if end < 0 or end + 1 >= len(text) or text[end + 1] != ":":
            raise PolicyError("INVALID_ADDRESS", f"{field} must use [IPv6]:port syntax", field)
        host = text[1:end]
        port_text = text[end + 2 :]
    else:
        if text.count(":") != 1:
            raise PolicyError("INVALID_ADDRESS", f"{field} must be a literal IP and port", field)
        host, port_text = text.rsplit(":", 1)

    if not port_text.isascii() or not port_text.isdigit():
        raise PolicyError("INVALID_PORT", f"{field} has a non-numeric port", field)
    try:
        port = int(port_text, 10)
    except ValueError as exc:  # defensive; isdigit above should catch it
        raise PolicyError("INVALID_PORT", f"{field} has an invalid port", field) from exc
    port = _parse_port(port, field, allow_zero=allow_port_zero)

    try:
        ip = ipaddress.ip_address(host)
    except ValueError as exc:
        raise PolicyError("INVALID_ADDRESS", f"{field} must contain a literal IP address", field) from exc
    if loopback_only and not ip.is_loopback:
        raise PolicyError("LOOPBACK_REQUIRED", f"{field} must bind or connect through a loopback address", field)
    canonical_host = str(ip)
    return canonical_host, port


def _parse_upstream(raw: Any, field: str) -> Upstream:
    host, port = _parse_host_port(raw, field, loopback_only=False)
    ip = ipaddress.ip_address(host)
    scheme = "tcp" if ip.version == 6 else "udp"
    addr = f"{scheme}://{format_host_port(host, port)}"
    return Upstream(addr=addr, host=host, port=port, display=format_host_port(host, port))


def _parse_private_dns(raw: Any) -> str:
    if raw is None:
        return DEFAULT_PRIVATE_DNS
    if not isinstance(raw, str):
        raise PolicyError("INVALID_PRIVATE_DNS", "privateDns must be 'refused' or a loopback IP:port", "privateDns")
    value = raw.strip().lower()
    if value == "refused":
        return value
    host, port = _parse_host_port(raw, "privateDns", loopback_only=True)
    return format_host_port(host, port)


def _normalize_domain(raw: Any, field: str, index: int) -> str:
    location = f"{field}[{index}]"
    if not isinstance(raw, str):
        raise PolicyError("INVALID_DOMAIN", f"{location} must be a domain string", location)
    if raw != raw.strip():
        raise PolicyError("INVALID_DOMAIN", f"{location} must not have surrounding whitespace", location)
    if any(ord(ch) < 32 or ord(ch) == 127 or ch.isspace() for ch in raw):
        raise PolicyError("INVALID_DOMAIN", f"{location} contains whitespace or control characters", location)
    if "://" in raw or "/" in raw or "@" in raw or "?" in raw or "#" in raw:
        raise PolicyError("INVALID_DOMAIN", f"{location} must be a bare domain suffix", location)
    if raw.startswith(".") or ".." in raw:
        raise PolicyError("INVALID_DOMAIN", f"{location} has an empty label", location)
    if any(marker in raw for marker in ("*", "?", "[", "]", ":")):
        raise PolicyError("INVALID_DOMAIN", f"{location} must not contain wildcards, ports, or IPv6 syntax", location)

    try:
        ascii_name = raw.encode("idna").decode("ascii")
    except UnicodeError as exc:
        raise PolicyError("INVALID_DOMAIN", f"{location} is not a valid internationalized domain", location) from exc
    name = ascii_name.rstrip(".").lower()
    if not name or len(name) > MAX_DOMAIN_LENGTH:
        raise PolicyError("INVALID_DOMAIN", f"{location} must be between 1 and {MAX_DOMAIN_LENGTH} ASCII characters", location)

    labels = name.split(".")
    if len(labels) < 2:
        raise PolicyError("SINGLE_LABEL_DOMAIN", f"{location} must contain at least two labels and cannot be a single-label name", location)
    for label in labels:
        if not label or len(label) > MAX_LABEL_LENGTH:
            raise PolicyError("INVALID_DOMAIN", f"{location} has a label longer than {MAX_LABEL_LENGTH} characters", location)
        if label.startswith("-") or label.endswith("-"):
            raise PolicyError("INVALID_DOMAIN", f"{location} has a label starting or ending with a hyphen", location)
        if not re.fullmatch(r"[a-z0-9-]+", label):
            raise PolicyError("INVALID_DOMAIN", f"{location} contains characters outside letters, digits, and hyphens", location)

    # Reject numeric-looking names such as 127.0.0.1, 192.0.2.1, or 127.1.
    # A real DNS name always needs at least one non-numeric top-level label.
    if labels[-1].isdigit():
        raise PolicyError("IP_LITERAL_NOT_ALLOWED", f"{location} must not be an IP address", location)
    return name


def _normalize_domain_list(raw: Any, field: str) -> tuple[str, ...]:
    if not isinstance(raw, list):
        raise PolicyError("INVALID_LIST", f"{field} must be a JSON array", field)
    if len(raw) > MAX_DOMAINS_PER_LIST:
        raise PolicyError("TOO_MANY_DOMAINS", f"{field} may contain at most {MAX_DOMAINS_PER_LIST} entries", field)
    result: list[str] = []
    seen: set[str] = set()
    for index, item in enumerate(raw):
        domain = _normalize_domain(item, field, index)
        if domain in seen:
            raise PolicyError(
                "DUPLICATE_DOMAIN",
                f"{field}[{index}] duplicates '{domain}'",
                f"{field}[{index}]",
            )
        seen.add(domain)
        result.append(domain)
    return tuple(result)


def _is_suffix_or_same(candidate: str, suffix: str) -> bool:
    return candidate == suffix or candidate.endswith("." + suffix)


def _overlap(a: str, b: str) -> bool:
    return _is_suffix_or_same(a, b) or _is_suffix_or_same(b, a)


def _validate_policy_mapping(raw: Any) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise PolicyError("INVALID_POLICY", "policy must be a JSON object")
    allowed = {"version", "gatewayDomains", "privateDomains", "listen", "exitListen", "mihomoDns", "realDns", "privateDns", "cacheSize", "timeoutMs"}
    unknown = sorted(set(raw) - allowed)
    if unknown:
        raise PolicyError("UNKNOWN_FIELD", f"unknown policy field(s): {', '.join(unknown)}", unknown[0])
    if "version" not in raw:
        raise PolicyError("MISSING_VERSION", "version is required", "version")
    version = raw["version"]
    if isinstance(version, bool) or not isinstance(version, int) or version != SCHEMA_VERSION:
        raise PolicyError("UNSUPPORTED_VERSION", f"only policy version {SCHEMA_VERSION} is supported", "version")
    return raw


def _check_domain_sets(
    gateway: tuple[str, ...],
    private: tuple[str, ...],
) -> None:
    if len(gateway) + len(private) > MAX_TOTAL_DOMAINS:
        raise PolicyError("TOO_MANY_DOMAINS", f"combined domain lists may contain at most {MAX_TOTAL_DOMAINS} entries")

    for index, domain in enumerate(gateway):
        field = f"gatewayDomains[{index}]"
        for protected in BUILTIN_PROTECTED_SUFFIXES:
            if _is_suffix_or_same(domain, protected):
                raise PolicyError(
                    "PROTECTED_DOMAIN",
                    f"{field} '{domain}' overlaps built-in protected suffix '{protected}'",
                    field,
                )
        for index2, other in enumerate(gateway):
            if index2 < index and _overlap(domain, other):
                raise PolicyError(
                    "OVERLAPPING_DOMAINS",
                    f"gatewayDomains entries '{other}' and '{domain}' overlap",
                    field,
                )
        for index2, other in enumerate(private):
            if _overlap(domain, other):
                raise PolicyError(
                    "CROSS_LIST_OVERLAP",
                    f"gatewayDomains '{domain}' overlaps privateDomains '{other}'",
                    field,
                )

    for index, domain in enumerate(private):
        field = f"privateDomains[{index}]"
        for index2, other in enumerate(private):
            if index2 < index and _overlap(domain, other):
                raise PolicyError(
                    "OVERLAPPING_DOMAINS",
                    f"privateDomains entries '{other}' and '{domain}' overlap",
                    field,
                )


def load_policy(
    raw: Any,
    *,
    listen: str | None = None,
    mihomo_dns: str | None = None,
    real_dns: str | None = None,
    private_dns: str | None = None,
    cache_size: int | None = None,
    timeout_ms: int | None = None,
    exit_listen: str | None = None,
) -> Policy:
    mapping = _validate_policy_mapping(raw)
    gateway = _normalize_domain_list(mapping.get("gatewayDomains", []), "gatewayDomains")
    private = _normalize_domain_list(mapping.get("privateDomains", []), "privateDomains")
    _check_domain_sets(gateway, private)

    listen_value = listen if listen is not None else mapping.get("listen", DEFAULT_LISTEN)
    listen_host, listen_port = _parse_host_port(listen_value, "listen", loopback_only=True)
    exit_value = exit_listen if exit_listen is not None else mapping.get("exitListen")
    exit_host: str | None = None
    exit_port: int | None = None
    if exit_value is not None:
        exit_host, exit_port = _parse_host_port(exit_value, "exitListen", loopback_only=True)
    mihomo_value = mihomo_dns if mihomo_dns is not None else mapping.get("mihomoDns", DEFAULT_MIHOMO_DNS)
    mihomo_upstream = _parse_upstream(mihomo_value, "mihomoDns")
    if not _is_loopback_host(mihomo_upstream.host):
        raise PolicyError("LOOPBACK_REQUIRED", "mihomoDns must be a loopback address for this pilot", "mihomoDns")
    real_value = real_dns if real_dns is not None else mapping.get("realDns", DEFAULT_REAL_DNS)
    real_upstream = _parse_upstream(real_value, "realDns")
    private_value = private_dns if private_dns is not None else mapping.get("privateDns", DEFAULT_PRIVATE_DNS)
    resolved_private_dns = _parse_private_dns(private_value)

    if (listen_host, listen_port) == (mihomo_upstream.host, mihomo_upstream.port):
        raise PolicyError("UPSTREAM_LOOP", "mihomoDns must not point at the OxiDNS listener itself", "mihomoDns")
    if (listen_host, listen_port) == (real_upstream.host, real_upstream.port):
        raise PolicyError("UPSTREAM_LOOP", "realDns must not point at the OxiDNS listener itself", "realDns")
    if resolved_private_dns != "refused":
        private_host, private_port = _parse_host_port(resolved_private_dns, "privateDns", loopback_only=True)
        if (private_host, private_port) == (listen_host, listen_port):
            raise PolicyError("UPSTREAM_LOOP", "privateDns must not point at the OxiDNS listener itself", "privateDns")
        if (private_host, private_port) == (mihomo_upstream.host, mihomo_upstream.port):
            raise PolicyError("DUPLICATE_UPSTREAM", "privateDns must not point at the same endpoint as mihomoDns", "privateDns")
        if (private_host, private_port) == (real_upstream.host, real_upstream.port):
            raise PolicyError("DUPLICATE_UPSTREAM", "privateDns must not point at the same endpoint as realDns", "privateDns")
    if (mihomo_upstream.host, mihomo_upstream.port) == (real_upstream.host, real_upstream.port):
        raise PolicyError("DUPLICATE_UPSTREAM", "mihomoDns and realDns must use different endpoints", "mihomoDns")
    endpoints = {
        "listen": (listen_host, listen_port),
        "mihomoDns": (mihomo_upstream.host, mihomo_upstream.port),
        "realDns": (real_upstream.host, real_upstream.port),
    }
    if resolved_private_dns != "refused":
        private_host, private_port = _parse_host_port(resolved_private_dns, "privateDns", loopback_only=True)
        endpoints["privateDns"] = (private_host, private_port)
    if exit_host is not None and exit_port is not None:
        exit_endpoint = (exit_host, exit_port)
        for field, endpoint in endpoints.items():
            if exit_endpoint == endpoint:
                raise PolicyError(
                    "ENDPOINT_CONFLICT",
                    f"exitListen must not use the same endpoint as {field}",
                    "exitListen",
                )
        endpoints["exitListen"] = exit_endpoint

    cache_value = cache_size if cache_size is not None else mapping.get("cacheSize", DEFAULT_CACHE_SIZE)
    if isinstance(cache_value, bool) or not isinstance(cache_value, int) or not 64 <= cache_value <= 65536:
        raise PolicyError("INVALID_CACHE_SIZE", "cacheSize must be an integer between 64 and 65536", "cacheSize")
    timeout_value = timeout_ms if timeout_ms is not None else mapping.get("timeoutMs", DEFAULT_TIMEOUT_MS)
    if isinstance(timeout_value, bool) or not isinstance(timeout_value, int) or not 100 <= timeout_value <= MAX_TIMEOUT_MS:
        raise PolicyError("INVALID_TIMEOUT", f"timeoutMs must be an integer between 100 and {MAX_TIMEOUT_MS}", "timeoutMs")

    return Policy(
        version=SCHEMA_VERSION,
        gateway_domains=gateway,
        private_domains=private,
        listen_host=listen_host,
        listen_port=listen_port,
        mihomo_dns=mihomo_upstream,
        real_dns=real_upstream,
        private_dns=resolved_private_dns,
        cache_size=cache_value,
        timeout_ms=timeout_value,
        exit_listen_host=exit_host,
        exit_listen_port=exit_port,
    )


def normalized_policy_json(policy: Policy) -> dict[str, Any]:
    result: dict[str, Any] = {
        "version": policy.version,
        "gatewayDomains": list(policy.gateway_domains),
        "privateDomains": list(policy.private_domains),
        "listen": policy.listen,
        "mihomoDns": policy.mihomo_dns.display,
        "realDns": policy.real_dns.display,
        "privateDns": policy.private_dns,
        "cacheSize": policy.cache_size,
        "timeoutMs": policy.timeout_ms,
    }
    if policy.exit_listen is not None:
        result["exitListen"] = policy.exit_listen
    return result


def _yaml_scalar(value: Any, *, indent: int = 0) -> str:
    if value is None:
        return "null"
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, int):
        return str(value)
    if isinstance(value, str):
        # JSON strings are valid YAML 1.2 double-quoted scalars.  They also
        # make whitespace, punctuation, and non-ASCII values unambiguous.
        return json.dumps(value, ensure_ascii=False)
    if isinstance(value, list):
        if not value:
            return "[]"
        lines: list[str] = []
        for item in value:
            rendered = _yaml_value(item, indent + 2)
            if rendered.startswith("\n"):
                lines.append(" " * (indent + 2) + "-" + rendered)
            else:
                lines.append(" " * (indent + 2) + "- " + rendered)
        return "\n" + "\n".join(lines)
    if isinstance(value, dict):
        if not value:
            return "{}"
        lines = []
        for key, item in value.items():
            rendered = _yaml_value(item, indent + 2)
            if rendered.startswith("\n"):
                lines.append(" " * (indent + 2) + f"{key}:" + rendered)
            else:
                lines.append(" " * (indent + 2) + f"{key}: {rendered}")
        return "\n" + "\n".join(lines)
    raise TypeError(f"unsupported YAML value type: {type(value).__name__}")


def _yaml_value(value: Any, indent: int = 0) -> str:
    if isinstance(value, (dict, list)):
        return _yaml_scalar(value, indent=indent)
    return _yaml_scalar(value)


def dump_yaml(document: dict[str, Any]) -> str:
    """Serialize the narrow YAML subset used by our generated config."""

    lines: list[str] = []
    for key, value in document.items():
        if isinstance(value, (dict, list)):
            rendered = _yaml_scalar(value, indent=0)
            lines.append(f"{key}:{rendered}")
        else:
            lines.append(f"{key}: {_yaml_scalar(value)}")
    return "\n".join(lines) + "\n"


def build_oxidns_config(policy: Policy) -> dict[str, Any]:
    timeout = f"{policy.timeout_ms}ms"
    cache_args = {
        "size": policy.cache_size,
        "short_circuit": True,
        "cache_negative": True,
        "max_positive_ttl": 300,
        "max_negative_ttl": 60,
        "negative_ttl_without_soa": 30,
        "ecs_in_key": False,
    }
    plugins: list[dict[str, Any]] = [
        {
            "tag": "forward_real",
            "type": "forward",
            "args": {
                "concurrent": 1,
                "short_circuit": True,
                "upstreams": [
                    {
                        "tag": "real_upstream",
                        "addr": policy.real_dns.addr,
                        "timeout": timeout,
                        "insecure_skip_verify": False,
                    }
                ],
            },
        },
        {
            "tag": "forward_mihomo",
            "type": "forward",
            "args": {
                "concurrent": 1,
                "short_circuit": True,
                "upstreams": [
                    {
                        "tag": "mihomo_upstream",
                        "addr": policy.mihomo_dns.addr,
                        "timeout": timeout,
                        "insecure_skip_verify": False,
                    }
                ],
            },
        },
    ]

    if policy.private_dns != "refused":
        private_host, private_port = _parse_host_port(policy.private_dns, "privateDns", loopback_only=True)
        private_addr = f"{'tcp' if ':' in private_host else 'udp'}://{format_host_port(private_host, private_port)}"
        plugins.append(
            {
                "tag": "forward_private",
                "type": "forward",
                "args": {
                    "concurrent": 1,
                    "short_circuit": True,
                    "upstreams": [
                        {
                            "tag": "private_upstream",
                            "addr": private_addr,
                            "timeout": timeout,
                            "insecure_skip_verify": False,
                        }
                    ],
                },
            }
        )

    # Built-in protected suffixes are enforced in the generated runtime policy
    # as well as in the validator.  This is defense in depth if a future UI or
    # manual edit bypasses the validator.
    protected_exps = [f"domain:{name}" for name in BUILTIN_PROTECTED_SUFFIXES] + [
        f"domain:{name}" for name in policy.private_domains
    ]
    plugins.append(
        {
            "tag": "protected_domain_set",
            "type": "domain_set",
            "args": {"exps": protected_exps},
        }
    )
    if policy.gateway_domains:
        plugins.append(
            {
                "tag": "gateway_domain_set",
                "type": "domain_set",
                "args": {"exps": [f"domain:{name}" for name in policy.gateway_domains]},
            }
        )

    # Private and gateway branches live in isolated sequences reached with
    # `goto`, so an upstream failure can never fall through to forward_real.
    # A forward error is returned by OxiDNS as SERVFAIL.  short_circuit=true
    # returns ExecStep::Stop after a successful upstream response.
    if policy.private_dns == "refused":
        private_rules: list[dict[str, Any]] = [{"exec": "reject REFUSED"}]
    else:
        private_rules = [{"exec": "$forward_private"}]
    plugins.append({"tag": "seq_private", "type": "sequence", "args": private_rules})

    plugins.append({"tag": "cache_pilot", "type": "cache", "args": cache_args})

    if policy.gateway_domains:
        plugins.append(
            {
                "tag": "seq_gateway",
                "type": "sequence",
                "args": [{"exec": "$forward_mihomo"}],
            }
        )

    # OxiDNS cache is a with-next executor: it runs the remaining rules and
    # then stores their response.  Therefore the cache is placed after the
    # private and gateway classification rules, while the real forwarder is
    # placed immediately after it.  Gateway and private branches use goto and
    # never enter this cache, so Fake-IP and private answers are never stored.
    # In OxiDNS v1.7.1, forward returns ExecStep::Stop on success, so cache's
    # post-stage stores the response and the sequence ends without reaching
    # the trailing accept.  The trailing accept is defensive.
    rules: list[dict[str, Any]] = [
        {"matches": "qname regexp:^[^.]+$", "exec": "goto seq_private"},
        {"matches": "qname $protected_domain_set", "exec": "goto seq_private"},
    ]
    if policy.gateway_domains:
        rules.append({"matches": "qname $gateway_domain_set", "exec": "goto seq_gateway"})
    rules.append({"exec": "$cache_pilot"})
    rules.extend([{"exec": "$forward_real"}, {"exec": "accept"}])
    plugins.append({"tag": "seq_main", "type": "sequence", "args": rules})
    if policy.exit_listen is not None:
        exit_cache_args = dict(cache_args)
        exit_cache_args["size"] = max(64, policy.cache_size // 2)
        plugins.append({"tag": "cache_exit", "type": "cache", "args": exit_cache_args})
        plugins.append(
            {
                "tag": "seq_exit",
                "type": "sequence",
                "args": [
                    {"matches": "qname regexp:^[^.]+$", "exec": "goto seq_private"},
                    {"matches": "qname $protected_domain_set", "exec": "goto seq_private"},
                    {"exec": "$cache_exit"},
                    {"exec": "$forward_real"},
                    {"exec": "accept"},
                ],
            }
        )
    plugins.extend(
        [
            {
                "tag": "udp_server_loopback",
                "type": "udp_server",
                "args": {"entry": "seq_main", "listen": policy.listen},
            },
            {
                "tag": "tcp_server_loopback",
                "type": "tcp_server",
                "args": {"entry": "seq_main", "listen": policy.listen, "idle_timeout": 10},
            },
        ]
    )
    if policy.exit_listen is not None:
        plugins.extend(
            [
                {
                    "tag": "udp_server_exit",
                    "type": "udp_server",
                    "args": {"entry": "seq_exit", "listen": policy.exit_listen},
                },
                {
                    "tag": "tcp_server_exit",
                    "type": "tcp_server",
                    "args": {"entry": "seq_exit", "listen": policy.exit_listen, "idle_timeout": 10},
                },
            ]
        )

    return {
        "runtime": {"worker_threads": 1},
        "log": {"level": "info"},
        "network": {
            "outbound": {
                "default": "direct",
                "profiles": {"direct": {"resolver": "system", "proxy": "none"}},
            }
        },
        "plugins": plugins,
    }


def build_mihomo_patch(policy: Policy) -> dict[str, Any]:
    """Return an additive, non-routing fragment for human review.

    This is deliberately not a complete Mihomo configuration.  It cannot be
    copied over a live config and must not be applied automatically by this
    pilot tool.
    """

    return {
        "dns": {
            "enable": True,
            "listen": policy.mihomo_dns.display,
            "ipv6": True,
            "enhanced-mode": "fake-ip",
            "fake-ip-range": "198.18.0.0/16",
            "fake-ip-filter": ["*.lan", "*.local", "*.localdomain", "*.home.arpa"] + list(policy.private_domains),
        },
    }


def _sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def render_artifacts(policy: Policy) -> dict[str, bytes]:
    normalized = normalized_policy_json(policy)
    normalized_bytes = (json.dumps(normalized, ensure_ascii=False, indent=2, sort_keys=True) + "\n").encode("utf-8")
    oxidns_bytes = dump_yaml(build_oxidns_config(policy)).encode("utf-8")
    patch_bytes = dump_yaml(build_mihomo_patch(policy)).encode("utf-8")
    manifest = {
        "toolVersion": TOOL_VERSION,
        "schemaVersion": SCHEMA_VERSION,
        "oxidnsVersion": OXIDNS_VERSION,
        "pilotOnly": True,
        "applyAutomatically": False,
        "files": {
            "oxidns.yaml": {"sha256": _sha256(oxidns_bytes), "bytes": len(oxidns_bytes)},
            "mihomo-dns.patch.yaml": {"sha256": _sha256(patch_bytes), "bytes": len(patch_bytes)},
            "policy.normalized.json": {"sha256": _sha256(normalized_bytes), "bytes": len(normalized_bytes)},
        },
        "warnings": [
            "Offline generator only. It does not install OxiDNS, edit Mihomo, change DNS, or alter routes.",
            "Generated config targets OxiDNS v1.7.1 and must be checked with the matching binary before use.",
            "Real DNS upstream defaults to RFC 5737 documentation address 192.0.2.53 and cannot answer public queries.",
            "Only queries sent to the loopback listener are affected. System DNS, browser DoH, cached answers, direct-IP connections, and TUN traffic bypass it.",
            "Private and MagicDNS domains are refused or sent only to --private-dns; they are never sent to the public upstream.",
            "Built-in protected suffixes and single-label queries are handled in isolated private/gateway sequences and cannot fall through to the public upstream.",
            "Mihomo Fake-IP responses require the client to use the same Mihomo instance for subsequent traffic. This pilot does not route clients automatically.",
            "mihomo-dns.patch.yaml is only a DNS review fragment. Merge it into the existing Mihomo DNS settings manually; it deliberately does not include or alter TUN routes.",
            "Main listener caches only after private and gateway matching, so Fake-IP answers are never cached there. Optional exit listener uses its own cache and real upstream only.",
            "Exit listener shares the protected-domain branch; gatewayDomains are deliberately ignored there and resolved through the real upstream.",
        ],
    }
    manifest_bytes = (json.dumps(manifest, ensure_ascii=False, indent=2, sort_keys=True) + "\n").encode("utf-8")
    return {
        "oxidns.yaml": oxidns_bytes,
        "mihomo-dns.patch.yaml": patch_bytes,
        "policy.normalized.json": normalized_bytes,
        "manifest.json": manifest_bytes,
    }


def _write_artifacts(out_dir: Path, artifacts: dict[str, bytes], *, force: bool) -> None:
    out_dir = out_dir.resolve()
    if out_dir.exists() and not out_dir.is_dir():
        raise OSError(f"output path is not a directory: {out_dir}")
    if out_dir.exists():
        existing = [name for name in artifacts if (out_dir / name).exists()]
        if existing and not force:
            raise PolicyError(
                "OUTPUT_EXISTS",
                f"refusing to overwrite existing generated file(s): {', '.join(sorted(existing))}; use --force",
            )
    out_dir.mkdir(parents=True, exist_ok=True)
    for name, data in artifacts.items():
        target = out_dir / name
        if target.exists() and not force:
            raise PolicyError("OUTPUT_EXISTS", f"refusing to overwrite existing file: {name}; use --force")
        fd, temp_name = tempfile.mkstemp(prefix=f".{name}.", suffix=".tmp", dir=str(out_dir))
        try:
            with os.fdopen(fd, "wb") as handle:
                handle.write(data)
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(temp_name, target)
        except Exception:
            try:
                os.unlink(temp_name)
            except OSError:
                pass
            raise


def _normalize_query_name(raw: str) -> str:
    if not isinstance(raw, str):
        raise PolicyError("INVALID_QUERY", "query name must be a string")
    if any(ord(ch) < 32 or ord(ch) == 127 or ch.isspace() for ch in raw):
        raise PolicyError("INVALID_QUERY", "query name contains whitespace or control characters")
    if "://" in raw or "/" in raw or "@" in raw or "?" in raw or "#" in raw:
        raise PolicyError("INVALID_QUERY", "query name must be a bare DNS name")
    try:
        name = raw.encode("idna").decode("ascii").rstrip(".").lower()
    except UnicodeError as exc:
        raise PolicyError("INVALID_QUERY", "query name is not a valid DNS name") from exc
    if not name or len(name) > MAX_DOMAIN_LENGTH or ".." in name or name.startswith("."):
        raise PolicyError("INVALID_QUERY", "query name is not a valid DNS name")
    labels = name.split(".")
    if any(not label or len(label) > MAX_LABEL_LENGTH for label in labels):
        raise PolicyError("INVALID_QUERY", "query name has an invalid label")
    if not re.fullmatch(r"[a-z0-9._-]+", name):
        raise PolicyError("INVALID_QUERY", "query name contains unsupported characters")
    return name


def _matches_suffix(query: str, suffix: str) -> bool:
    return query == suffix or query.endswith("." + suffix)


def simulate_query(policy: Policy, query_name: str, *, entry: str = "main") -> dict[str, Any]:
    """Model the generated sequence without sending any DNS packet.

    This is a policy table evaluator, not an OxiDNS runtime.  Runtime behavior
    must still be verified with `oxidns check` and local mock tests.
    """

    name = _normalize_query_name(query_name)
    single_label = "." not in name
    if entry not in ("main", "exit"):
        raise PolicyError("INVALID_ENTRY", "entry must be 'main' or 'exit'")
    if entry == "exit" and policy.exit_listen is None:
        raise PolicyError("EXIT_LISTENER_DISABLED", "exit listener is not configured")

    def result(route: str, reason: str, upstream: str) -> dict[str, Any]:
        return {
            "query": name,
            "entry": entry,
            "route": route,
            "reason": reason,
            "upstream": upstream,
            "leaksToPublic": False,
        }

    if single_label:
        return result("private", "single_label_protected", policy.private_dns)

    for suffix in policy.private_domains:
        if _matches_suffix(name, suffix):
            return result("private", f"private_suffix:{suffix}", policy.private_dns)

    for suffix in BUILTIN_PROTECTED_SUFFIXES:
        if _matches_suffix(name, suffix):
            return result("private", f"builtin_protected:{suffix}", policy.private_dns)

    # Reverse PTR names are protected by the built-in arpa suffix above.
    if entry == "main":
        for suffix in policy.gateway_domains:
            if _matches_suffix(name, suffix):
                return result("mihomo", f"gateway_suffix:{suffix}", policy.mihomo_dns.display)

    return result("real", "default_real", policy.real_dns.display)


def _unique_fields(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON field")
        result[key] = value
    return result


def _reject_constant(value: str) -> None:
    raise ValueError(f"non-finite number {value}")


def _load_policy_file(path: Path) -> Any:
    limit = 64 * 1024
    try:
        with path.open("rb") as source:
            raw = source.read(limit + 1)
    except OSError as exc:
        raise PolicyError("POLICY_READ_FAILED", f"cannot read policy file: {exc}") from exc
    if len(raw) > limit:
        raise PolicyError("POLICY_TOO_LARGE", "policy file must be at most 64 KiB")
    try:
        return json.loads(raw.decode("utf-8"), object_pairs_hook=_unique_fields, parse_constant=_reject_constant)
    except (ValueError, RecursionError) as exc:
        raise PolicyError("INVALID_JSON", f"policy file is not valid JSON: {exc}") from exc


def _build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="orbit-dns-split",
        description="Offline generator and validator for the Orbit OxiDNS + Mihomo DNS split pilot.",
    )
    parser.add_argument("--version", action="version", version=f"orbit-dns-split {TOOL_VERSION} (OxiDNS {OXIDNS_VERSION} pilot)")
    subparsers = parser.add_subparsers(dest="command", required=True)

    def add_policy_args(sub: argparse.ArgumentParser) -> None:
        sub.add_argument("--policy", required=True, help="Path to the minimal policy JSON file")
        sub.add_argument("--listen", help=f"Loopback listener host:port (default {DEFAULT_LISTEN})")
        sub.add_argument("--mihomo-dns", help=f"Loopback Mihomo DNS host:port (default {DEFAULT_MIHOMO_DNS})")
        sub.add_argument("--real-dns", help=f"Real public DNS upstream host:port (default documentation-only {DEFAULT_REAL_DNS})")
        sub.add_argument("--private-dns", help="Private/MagicDNS upstream: 'refused' (default) or a loopback host:port")
        sub.add_argument("--cache-size", type=int, help=f"OxiDNS cache entries (default {DEFAULT_CACHE_SIZE})")
        sub.add_argument("--timeout-ms", type=int, help=f"Per-upstream timeout in milliseconds (default {DEFAULT_TIMEOUT_MS})")
        sub.add_argument("--exit-listen", help="Optional second loopback listener for real-only exit resolution (e.g. 127.0.0.1:15354)")

    validate_parser = subparsers.add_parser("validate", help="Validate and normalize policy without writing files")
    add_policy_args(validate_parser)
    validate_parser.add_argument("--json", action="store_true", dest="json_output", help="Print normalized JSON only")

    generate_parser = subparsers.add_parser("generate", help="Generate OxiDNS config, Mihomo patch fragment, normalized policy, and manifest")
    add_policy_args(generate_parser)
    generate_parser.add_argument("--out", required=True, help="Output directory")
    generate_parser.add_argument("--force", action="store_true", help="Overwrite generated files if they already exist")
    generate_parser.add_argument("--json", action="store_true", dest="json_output", help="Print machine-readable result")

    simulate_parser = subparsers.add_parser("simulate", help="Evaluate one or more query names against the policy model (no DNS traffic)")
    add_policy_args(simulate_parser)
    simulate_parser.add_argument("--query", action="append", required=True, help="Query name to evaluate; repeat for multiple names")
    simulate_parser.add_argument("--entry", choices=("main", "exit"), default="main", help="Listener entry to simulate (default main)")
    simulate_parser.add_argument("--json", action="store_true", dest="json_output", help="Print JSON result")
    return parser


def _override_kwargs(args: argparse.Namespace) -> dict[str, Any]:
    return {
        "listen": args.listen,
        "mihomo_dns": args.mihomo_dns,
        "real_dns": args.real_dns,
        "private_dns": args.private_dns,
        "cache_size": args.cache_size,
        "timeout_ms": args.timeout_ms,
        "exit_listen": args.exit_listen,
    }


def _print_error(error: PolicyError, *, json_output: bool) -> None:
    if json_output:
        print(json.dumps({"ok": False, "error": error.as_dict()}, ensure_ascii=False, sort_keys=True))
    else:
        field = f" [{error.field}]" if error.field else ""
        print(f"error {error.code}{field}: {error.message}", file=sys.stderr)


def main(argv: Iterable[str] | None = None) -> int:
    parser = _build_parser()
    args = parser.parse_args(list(argv) if argv is not None else None)
    json_output = bool(getattr(args, "json_output", False))
    try:
        raw_policy = _load_policy_file(Path(args.policy))
        policy = load_policy(raw_policy, **_override_kwargs(args))
        if args.command == "validate":
            normalized = normalized_policy_json(policy)
            if json_output:
                print(json.dumps({"ok": True, "policy": normalized}, ensure_ascii=False, sort_keys=True))
            else:
                print(json.dumps(normalized, ensure_ascii=False, indent=2, sort_keys=True))
            return 0
        if args.command == "generate":
            artifacts = render_artifacts(policy)
            _write_artifacts(Path(args.out), artifacts, force=args.force)
            result = {
                "ok": True,
                "outputDirectory": str(Path(args.out).resolve()),
                "files": sorted(artifacts),
                "policy": normalized_policy_json(policy),
            }
            if json_output:
                print(json.dumps(result, ensure_ascii=False, sort_keys=True))
            else:
                print(f"generated {len(artifacts)} files in {result['outputDirectory']}")
                for name in sorted(artifacts):
                    print(f"  {name}")
            return 0
        if args.command == "simulate":
            results = [simulate_query(policy, query, entry=args.entry) for query in args.query]
            if json_output:
                print(json.dumps({"ok": True, "results": results}, ensure_ascii=False, sort_keys=True))
            else:
                for result in results:
                    print(f"{result['query']} -> {result['route']} ({result['reason']}; upstream={result['upstream']})")
            return 0
    except PolicyError as error:
        _print_error(error, json_output=json_output)
        return 2
    except OSError as error:
        if json_output:
            print(json.dumps({"ok": False, "error": {"code": "IO_ERROR", "message": str(error)}}, ensure_ascii=False, sort_keys=True))
        else:
            print(f"error IO_ERROR: {error}", file=sys.stderr)
        return 1
    except Exception as error:  # pragma: no cover - last-resort CLI boundary
        if json_output:
            print(json.dumps({"ok": False, "error": {"code": "INTERNAL_ERROR", "message": str(error)}}, ensure_ascii=False, sort_keys=True))
        else:
            print(f"error INTERNAL_ERROR: {error}", file=sys.stderr)
        return 1
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
