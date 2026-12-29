from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "orbit_dns_split.py"
sys.path.insert(0, str(HERE))

import orbit_dns_split as dns  # noqa: E402


def policy(**overrides):
    base = {"version": 1, "gatewayDomains": [], "privateDomains": []}
    base.update(overrides)
    return base


class DomainValidationTests(unittest.TestCase):
    def test_normalizes_case_unicode_and_trailing_dot(self):
        loaded = dns.load_policy(policy(gatewayDomains=["Example.COM.", "bücher.org"]))
        self.assertEqual(loaded.gateway_domains, ("example.com", "xn--bcher-kva.org"))

    def test_rejects_duplicate_domains_after_normalization(self):
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(gatewayDomains=["Example.com", "example.com."]))
        self.assertEqual(ctx.exception.code, "DUPLICATE_DOMAIN")

    def test_rejects_cross_list_overlap_in_both_directions(self):
        for gateway, private in [(["example.com"], ["api.example.com"]), (["api.example.com"], ["example.com"])]:
            with self.assertRaises(dns.PolicyError) as ctx:
                dns.load_policy(policy(gatewayDomains=gateway, privateDomains=private))
            self.assertEqual(ctx.exception.code, "CROSS_LIST_OVERLAP")

    def test_rejects_overlap_inside_each_list(self):
        for field in ("gatewayDomains", "privateDomains"):
            with self.assertRaises(dns.PolicyError) as ctx:
                dns.load_policy(policy(**{field: ["example.com", "api.example.com"]}))
            self.assertEqual(ctx.exception.code, "OVERLAPPING_DOMAINS")

    def test_rejects_all_builtin_protected_suffixes_and_children(self):
        for protected in dns.BUILTIN_PROTECTED_SUFFIXES:
            with self.subTest(protected=protected):
                candidates = ["api." + protected]
                if "." in protected:
                    candidates.append(protected)
                for candidate in candidates:
                    with self.assertRaises(dns.PolicyError) as ctx:
                        dns.load_policy(policy(gatewayDomains=[candidate]))
                    self.assertEqual(ctx.exception.code, "PROTECTED_DOMAIN")

    def test_rejects_new_tailscale_management_suffixes(self):
        for domain in ("tailscale.com", "login.tailscale.com", "tailscale.io", "api.tailscale.io"):
            with self.assertRaises(dns.PolicyError) as ctx:
                dns.load_policy(policy(gatewayDomains=[domain]))
            self.assertEqual(ctx.exception.code, "PROTECTED_DOMAIN")

    def test_rejects_malformed_domains(self):
        invalid = [
            "localhost", "single-label", "127.0.0.1", "192.0.2.1", "127.1",
            "https://example.com", "*.example.com", "example.com:443", "foo bar.com",
            "example..com", ".example.com", "-bad.example.com", "bad-.example.com",
            "a" * 64 + ".com", "example.com/path", "user@example.com", "example.com?x",
            "example.com#x", "[::1]", "", "example.com\n", " example.com",
        ]
        for raw in invalid:
            with self.subTest(raw=raw):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(gatewayDomains=[raw]))

    def test_rejects_non_string_and_non_list_values(self):
        for value in ("example.com", 3, {}, [3], [None]):
            with self.subTest(value=value):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(gatewayDomains=value))
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(gatewayDomains=None))
        self.assertEqual(ctx.exception.code, "INVALID_LIST")

    def test_enforces_per_list_and_combined_limits(self):
        names = [f"d{i}.com" for i in range(129)]
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(gatewayDomains=names))
        self.assertEqual(ctx.exception.code, "TOO_MANY_DOMAINS")

        gateway = [f"g{i}.com" for i in range(64)]
        private = [f"p{i}.internal" for i in range(65)]
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(gatewayDomains=gateway, privateDomains=private))
        self.assertEqual(ctx.exception.code, "TOO_MANY_DOMAINS")

        loaded = dns.load_policy(policy(gatewayDomains=gateway[:64], privateDomains=private[:64]))
        self.assertEqual(len(loaded.gateway_domains) + len(loaded.private_domains), 128)

    def test_omitted_lists_default_to_empty(self):
        loaded = dns.load_policy({"version": 1})
        self.assertEqual(loaded.gateway_domains, ())
        self.assertEqual(loaded.private_domains, ())


class PolicyAndAddressTests(unittest.TestCase):
    def test_rejects_bad_version_and_unknown_fields(self):
        for raw in (
            {}, {"version": 2}, {"version": True}, {"version": "1"},
            {"version": 1, "secret": "x"}, [], "x", None,
        ):
            with self.subTest(raw=raw):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(raw)

    def test_defaults_are_loopback_and_documentation_only(self):
        loaded = dns.load_policy(policy())
        self.assertEqual(loaded.listen, "127.0.0.1:15353")
        self.assertEqual(loaded.mihomo_dns.display, "127.0.0.1:1053")
        self.assertEqual(loaded.real_dns.display, "192.0.2.53:53")
        self.assertEqual(loaded.private_dns, "refused")
        self.assertEqual(loaded.cache_size, 2048)
        self.assertEqual(loaded.timeout_ms, 1500)

    def test_listener_and_mihomo_must_be_loopback(self):
        bad_overrides = [
            {"listen": "0.0.0.0:15353"}, {"listen": ":15353"},
            {"listen": "100.64.0.1:15353"}, {"listen": "localhost:15353"},
            {"mihomo_dns": "192.0.2.1:53"}, {"mihomo_dns": "localhost:1053"},
            {"listen": "127.0.0.1:0"}, {"listen": "127.0.0.1:65536"},
            {"listen": "127.0.0.1"}, {"listen": "http://127.0.0.1:15353"},
        ]
        for override in bad_overrides:
            with self.subTest(override=override):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(), **override)

    def test_private_dns_is_refused_or_loopback_only(self):
        for raw in ("192.0.2.53:53", "100.64.0.1:53", "dns.example:53", "http://127.0.0.1:53"):
            with self.subTest(raw=raw):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(), private_dns=raw)
        self.assertEqual(dns.load_policy(policy(), private_dns="REFUSED").private_dns, "refused")
        self.assertEqual(dns.load_policy(policy(), private_dns="127.0.0.1:15354").private_dns, "127.0.0.1:15354")

    def test_rejects_self_referential_upstreams(self):
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(), mihomo_dns="127.0.0.1:15353")
        self.assertEqual(ctx.exception.code, "UPSTREAM_LOOP")
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(), real_dns="127.0.0.1:15353")
        self.assertEqual(ctx.exception.code, "UPSTREAM_LOOP")
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.load_policy(policy(), private_dns="127.0.0.1:15353")
        self.assertEqual(ctx.exception.code, "UPSTREAM_LOOP")

    def test_rejects_duplicate_upstream_endpoints(self):
        cases = [
            {"mihomo_dns": "127.0.0.1:1053", "real_dns": "127.0.0.1:1053"},
            {"private_dns": "127.0.0.1:1053", "mihomo_dns": "127.0.0.1:1053"},
            {"private_dns": "127.0.0.1:15354", "real_dns": "127.0.0.1:15354"},
        ]
        for override in cases:
            with self.subTest(override=override):
                with self.assertRaises(dns.PolicyError) as ctx:
                    dns.load_policy(policy(), **override)
                self.assertEqual(ctx.exception.code, "DUPLICATE_UPSTREAM")

    def test_exit_listener_validation_and_conflicts(self):
        loaded = dns.load_policy(policy(), exit_listen="127.0.0.1:15354")
        self.assertEqual(loaded.exit_listen, "127.0.0.1:15354")
        conflicts = [
            {"exit_listen": "127.0.0.1:15353"},
            {"exit_listen": "127.0.0.1:1053"},
            {"exit_listen": "192.0.2.53:53"},
            {"exit_listen": "0.0.0.0:15354"},
            {"exit_listen": "localhost:15354"},
            {"exit_listen": "127.0.0.1:15354", "private_dns": "127.0.0.1:15354"},
        ]
        for override in conflicts:
            with self.subTest(override=override):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(), **override)

    def test_ipv6_loopback_is_supported_and_canonicalized(self):
        loaded = dns.load_policy(
            policy(),
            listen="[::1]:15353",
            mihomo_dns="[::1]:1053",
            real_dns="[2001:4860:4860::8888]:53",
        )
        self.assertEqual(loaded.listen, "[::1]:15353")
        self.assertEqual(loaded.mihomo_dns.addr, "tcp://[::1]:1053")
        self.assertEqual(loaded.real_dns.addr, "tcp://[2001:4860:4860::8888]:53")

    def test_cache_and_timeout_bounds(self):
        for cache in (True, 63, 65537, "2048", 1.5):
            with self.subTest(cache=cache):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(), cache_size=cache)
        for timeout in (True, 99, 5001, "1500"):
            with self.subTest(timeout=timeout):
                with self.assertRaises(dns.PolicyError):
                    dns.load_policy(policy(), timeout_ms=timeout)


class GeneratedConfigTests(unittest.TestCase):
    def test_generated_oxidns_config_has_expected_pipeline(self):
        loaded = dns.load_policy(policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]))
        config = dns.build_oxidns_config(loaded)
        self.assertEqual(config["runtime"]["worker_threads"], 1)
        self.assertEqual(config["network"]["outbound"]["default"], "direct")
        plugins = {p["tag"]: p for p in config["plugins"]}
        self.assertEqual(plugins["forward_real"]["args"]["concurrent"], 1)
        self.assertEqual(plugins["forward_mihomo"]["args"]["concurrent"], 1)
        self.assertEqual(len(plugins["forward_real"]["args"]["upstreams"]), 1)
        self.assertEqual(len(plugins["forward_mihomo"]["args"]["upstreams"]), 1)
        self.assertFalse(plugins["forward_real"]["args"]["upstreams"][0]["insecure_skip_verify"])
        self.assertEqual(plugins["udp_server_loopback"]["args"]["listen"], "127.0.0.1:15353")
        self.assertEqual(plugins["tcp_server_loopback"]["args"]["listen"], "127.0.0.1:15353")
        rules = plugins["seq_main"]["args"]
        self.assertEqual(rules[0], {"matches": "qname regexp:^[^.]+$", "exec": "goto seq_private"})
        self.assertEqual(rules[1], {"matches": "qname $protected_domain_set", "exec": "goto seq_private"})
        self.assertEqual(rules[2], {"matches": "qname $gateway_domain_set", "exec": "goto seq_gateway"})
        self.assertEqual(rules[3], {"exec": "$cache_pilot"})
        self.assertEqual(rules[4], {"exec": "$forward_real"})
        self.assertEqual(rules[5], {"exec": "accept"})
        self.assertEqual(plugins["seq_private"]["args"], [{"exec": "reject REFUSED"}])
        self.assertEqual(plugins["seq_gateway"]["args"], [{"exec": "$forward_mihomo"}])

    def test_private_loopback_upstream_gets_separate_forwarder(self):
        loaded = dns.load_policy(policy(privateDomains=["corp.internal"]), private_dns="127.0.0.1:15354")
        config = dns.build_oxidns_config(loaded)
        plugins = {p["tag"]: p for p in config["plugins"]}
        self.assertIn("forward_private", plugins)
        self.assertEqual(plugins["forward_private"]["args"]["upstreams"][0]["addr"], "udp://127.0.0.1:15354")
        self.assertEqual(plugins["seq_private"]["args"], [{"exec": "$forward_private"}])
        self.assertEqual(plugins["seq_main"]["args"][0]["exec"], "goto seq_private")
        self.assertEqual(plugins["seq_main"]["args"][1]["exec"], "goto seq_private")

    def test_empty_lists_omit_unused_providers_and_still_forward_real(self):
        config = dns.build_oxidns_config(dns.load_policy(policy()))
        plugins = {p["tag"]: p for p in config["plugins"]}
        self.assertIn("protected_domain_set", plugins)
        self.assertNotIn("gateway_domain_set", plugins)
        self.assertNotIn("seq_gateway", plugins)
        self.assertEqual(plugins["seq_private"]["args"], [{"exec": "reject REFUSED"}])
        self.assertEqual(plugins["seq_main"]["args"][-2], {"exec": "$forward_real"})

    def test_exit_listener_has_isolated_cache_and_never_routes_gateway(self):
        loaded = dns.load_policy(
            policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]),
            exit_listen="127.0.0.1:15354",
        )
        config = dns.build_oxidns_config(loaded)
        plugins = {p["tag"]: p for p in config["plugins"]}
        self.assertIn("cache_pilot", plugins)
        self.assertIn("cache_exit", plugins)
        self.assertNotEqual(plugins["cache_pilot"]["args"], plugins["cache_exit"]["args"])
        self.assertEqual(plugins["udp_server_exit"]["args"]["listen"], "127.0.0.1:15354")
        self.assertEqual(plugins["tcp_server_exit"]["args"]["listen"], "127.0.0.1:15354")
        exit_rules = plugins["seq_exit"]["args"]
        self.assertEqual(exit_rules[0]["exec"], "goto seq_private")
        self.assertEqual(exit_rules[1]["exec"], "goto seq_private")
        self.assertEqual(exit_rules[2], {"exec": "$cache_exit"})
        self.assertEqual(exit_rules[3], {"exec": "$forward_real"})
        self.assertEqual(exit_rules[4], {"exec": "accept"})
        self.assertNotIn("mihomo", json.dumps(exit_rules).lower())
        self.assertNotIn("gateway", json.dumps(exit_rules).lower())

    def test_main_cache_is_after_private_and_gateway_matching(self):
        loaded = dns.load_policy(policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]))
        rules = {p["tag"]: p for p in dns.build_oxidns_config(loaded)["plugins"]}["seq_main"]["args"]
        cache_index = next(i for i, rule in enumerate(rules) if rule.get("exec") == "$cache_pilot")
        gateway_index = next(i for i, rule in enumerate(rules) if rule.get("exec") == "goto seq_gateway")
        private_index = next(i for i, rule in enumerate(rules) if rule.get("exec") == "goto seq_private")
        self.assertLess(private_index, cache_index)
        self.assertLess(gateway_index, cache_index)

    def test_yaml_is_deterministic_and_round_trip_safe_for_our_subset(self):
        loaded = dns.load_policy(policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]))
        first = dns.render_artifacts(loaded)
        second = dns.render_artifacts(loaded)
        self.assertEqual(first, second)
        self.assertIn(b'"domain:example.com"', first["oxidns.yaml"])
        self.assertNotIn(b"insecure_skip_verify: true", first["oxidns.yaml"])
        self.assertNotIn(b"0.0.0.0", first["oxidns.yaml"])
        self.assertNotIn(b"listen: \":", first["oxidns.yaml"])

    def test_manifest_hashes_match_files(self):
        loaded = dns.load_policy(policy(gatewayDomains=["example.com"]))
        artifacts = dns.render_artifacts(loaded)
        manifest = json.loads(artifacts["manifest.json"])
        for name, metadata in manifest["files"].items():
            self.assertEqual(metadata["sha256"], hashlib.sha256(artifacts[name]).hexdigest())
            self.assertEqual(metadata["bytes"], len(artifacts[name]))
        self.assertTrue(manifest["pilotOnly"])
        self.assertFalse(manifest["applyAutomatically"])

    def test_mihomo_fragment_has_no_credentials_or_routing_changes(self):
        loaded = dns.load_policy(policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]))
        patch = dns.build_mihomo_patch(loaded)
        self.assertNotIn("tun", patch)
        self.assertTrue(patch["dns"]["enable"])
        self.assertEqual(set(patch), {"dns"})
        self.assertEqual(patch["dns"]["fake-ip-range"], "198.18.0.0/16")
        self.assertEqual(patch["dns"]["fake-ip-filter"][-1], "corp.internal")
        rendered = json.dumps(patch).lower()
        for forbidden in ("password", "secret", "token", "api-key", "route:", "auto-route"):
            self.assertNotIn(forbidden, rendered)


class SimulationTests(unittest.TestCase):
    def setUp(self):
        self.policy = dns.load_policy(policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]))

    def test_suffix_boundary_avoids_false_matches(self):
        self.assertEqual(dns.simulate_query(self.policy, "example.com")["route"], "mihomo")
        self.assertEqual(dns.simulate_query(self.policy, "www.example.com")["route"], "mihomo")
        self.assertEqual(dns.simulate_query(self.policy, "notexample.com")["route"], "real")
        self.assertEqual(dns.simulate_query(self.policy, "corp.internal")["route"], "private")
        self.assertEqual(dns.simulate_query(self.policy, "notcorp.internal")["route"], "private")
        self.assertEqual(dns.simulate_query(self.policy, "notcorp.org")["route"], "real")

    def test_private_and_builtin_protected_never_route_to_real(self):
        for name in (
            "router.corp.internal", "printer.local", "host.lan", "gw.home.arpa",
            "foo.ts.net", "login.tailscale.com", "api.tailscale.io", "tailscale",
            "1.0.0.127.in-addr.arpa", "service.internal", "x.test", "x.invalid",
        ):
            with self.subTest(name=name):
                result = dns.simulate_query(self.policy, name)
                self.assertEqual(result["route"], "private")
                self.assertEqual(result["upstream"], "refused")

    def test_query_normalization_and_invalid_query_rejection(self):
        result = dns.simulate_query(self.policy, "WWW.Example.COM.")
        self.assertEqual(result["query"], "www.example.com")
        self.assertEqual(result["route"], "mihomo")
        for raw in ("", "bad name.com", "https://example.com", "a..b", "x" * 64 + ".com", "a@b.com"):
            with self.subTest(raw=raw):
                with self.assertRaises(dns.PolicyError):
                    dns.simulate_query(self.policy, raw)

    def test_exit_entry_never_uses_gateway_or_mihomo(self):
        loaded = dns.load_policy(
            policy(gatewayDomains=["example.com"], privateDomains=["corp.internal"]),
            exit_listen="127.0.0.1:15354",
        )
        result = dns.simulate_query(loaded, "www.example.com", entry="exit")
        self.assertEqual(result["route"], "real")
        self.assertEqual(result["upstream"], "192.0.2.53:53")
        private = dns.simulate_query(loaded, "router.corp.internal", entry="exit")
        self.assertEqual(private["route"], "private")
        self.assertEqual(private["upstream"], "refused")

    def test_exit_entry_requires_exit_listener(self):
        with self.assertRaises(dns.PolicyError) as ctx:
            dns.simulate_query(self.policy, "www.example.com", entry="exit")
        self.assertEqual(ctx.exception.code, "EXIT_LISTENER_DISABLED")


class CliTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.policy_path = self.root / "policy.json"

    def tearDown(self):
        self.temp.cleanup()

    def write_policy(self, value):
        self.policy_path.write_text(json.dumps(value), encoding="utf-8")

    def run_cli(self, *args):
        return subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *args],
            capture_output=True,
            text=True,
            encoding="utf-8",
            timeout=30,
        )

    def test_validate_json_contract(self):
        self.write_policy(policy(gatewayDomains=["Example.COM"], privateDomains=["corp.internal"]))
        result = self.run_cli("validate", "--policy", str(self.policy_path), "--json")
        self.assertEqual(result.returncode, 0, result.stderr)
        payload = json.loads(result.stdout)
        self.assertTrue(payload["ok"])
        self.assertEqual(payload["policy"]["gatewayDomains"], ["example.com"])
        self.assertEqual(payload["policy"]["listen"], "127.0.0.1:15353")

    def test_invalid_policy_returns_exit_2_and_structured_error(self):
        self.write_policy(policy(gatewayDomains=["api.local"]))
        result = self.run_cli("validate", "--policy", str(self.policy_path), "--json")
        self.assertEqual(result.returncode, 2)
        payload = json.loads(result.stdout)
        self.assertFalse(payload["ok"])
        self.assertEqual(payload["error"]["code"], "PROTECTED_DOMAIN")

    def test_missing_policy_returns_exit_2(self):
        result = self.run_cli("validate", "--policy", str(self.root / "missing.json"), "--json")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)["error"]["code"], "POLICY_READ_FAILED")

    def test_generate_refuses_overwrite_without_force(self):
        self.write_policy(policy(gatewayDomains=["example.com"]))
        out = self.root / "out"
        first = self.run_cli("generate", "--policy", str(self.policy_path), "--out", str(out), "--json")
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertEqual(sorted(p.name for p in out.iterdir()), ["manifest.json", "mihomo-dns.patch.yaml", "oxidns.yaml", "policy.normalized.json"])
        original = (out / "oxidns.yaml").read_bytes()

        second = self.run_cli("generate", "--policy", str(self.policy_path), "--out", str(out), "--json")
        self.assertEqual(second.returncode, 2)
        self.assertEqual(json.loads(second.stdout)["error"]["code"], "OUTPUT_EXISTS")
        self.assertEqual((out / "oxidns.yaml").read_bytes(), original)

        forced = self.run_cli("generate", "--policy", str(self.policy_path), "--out", str(out), "--force", "--json")
        self.assertEqual(forced.returncode, 0, forced.stderr)

    def test_generate_does_not_touch_existing_unrelated_file(self):
        self.write_policy(policy())
        out = self.root / "out"
        out.mkdir()
        (out / "notes.txt").write_text("keep", encoding="utf-8")
        result = self.run_cli("generate", "--policy", str(self.policy_path), "--out", str(out))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((out / "notes.txt").read_text(encoding="utf-8"), "keep")

    def test_generate_fails_if_out_is_a_file(self):
        self.write_policy(policy())
        out = self.root / "not-a-dir"
        out.write_text("x", encoding="utf-8")
        result = self.run_cli("generate", "--policy", str(self.policy_path), "--out", str(out), "--json")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout)["error"]["code"], "IO_ERROR")

    def test_cli_overrides_take_precedence(self):
        self.write_policy(policy(listen="127.0.0.1:15353", realDns="192.0.2.53:53"))
        result = self.run_cli(
            "validate", "--policy", str(self.policy_path), "--json",
            "--listen", "127.0.0.1:15355", "--mihomo-dns", "127.0.0.1:1055",
            "--real-dns", "198.51.100.53:53", "--private-dns", "127.0.0.1:15356",
            "--cache-size", "4096", "--timeout-ms", "2000",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        normalized = json.loads(result.stdout)["policy"]
        self.assertEqual(normalized["listen"], "127.0.0.1:15355")
        self.assertEqual(normalized["mihomoDns"], "127.0.0.1:1055")
        self.assertEqual(normalized["realDns"], "198.51.100.53:53")
        self.assertEqual(normalized["privateDns"], "127.0.0.1:15356")
        self.assertEqual(normalized["cacheSize"], 4096)
        self.assertEqual(normalized["timeoutMs"], 2000)

    def test_exit_listen_cli_override_and_simulate_entry(self):
        self.write_policy(policy(gatewayDomains=["example.com"]))
        result = self.run_cli(
            "simulate", "--policy", str(self.policy_path), "--json",
            "--exit-listen", "127.0.0.1:15354", "--entry", "exit",
            "--query", "www.example.com",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        row = json.loads(result.stdout)["results"][0]
        self.assertEqual(row["route"], "real")
        self.assertEqual(row["upstream"], "192.0.2.53:53")

    def test_simulate_json_output(self):
        self.write_policy(policy(gatewayDomains=["example.com"]))
        result = self.run_cli(
            "simulate", "--policy", str(self.policy_path), "--json",
            "--query", "www.example.com", "--query", "api.github.com",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = json.loads(result.stdout)["results"]
        self.assertEqual([row["route"] for row in rows], ["mihomo", "real"])

    def test_malformed_json_returns_exit_2(self):
        self.policy_path.write_text("{bad", encoding="utf-8")
        result = self.run_cli("validate", "--policy", str(self.policy_path), "--json")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)["error"]["code"], "INVALID_JSON")

    def test_policy_bytes_and_duplicate_fields(self):
        for raw, code in [(b'x' * 65537, 'POLICY_TOO_LARGE'), (bytes([255]), 'INVALID_JSON'),
                          (b'{"version":1,"privateDomains":["office.org"],"privateDomains":[]}', 'INVALID_JSON')]:
            self.policy_path.write_bytes(raw)
            with self.assertRaises(dns.PolicyError) as ctx:
                dns._load_policy_file(self.policy_path)
            self.assertEqual(ctx.exception.code, code)

    def test_non_finite_json_is_rejected(self):
        self.policy_path.write_text('{"version":NaN}', encoding="utf-8")
        result = self.run_cli("validate", "--policy", str(self.policy_path), "--json")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)["error"]["code"], "INVALID_JSON")


class SafetyTests(unittest.TestCase):
    def test_script_imports_only_standard_library(self):
        source = SCRIPT.read_text(encoding="utf-8")
        for forbidden in ("import socket", "import subprocess", "import urllib", "import requests", "import yaml"):
            self.assertNotIn(forbidden, source)

    def test_script_has_no_network_operations(self):
        source = SCRIPT.read_text(encoding="utf-8")
        for forbidden in ("socket.", "subprocess.", "os.system", "urllib.", "http.client", "requests."):
            self.assertNotIn(forbidden, source)


if __name__ == "__main__":
    unittest.main()
