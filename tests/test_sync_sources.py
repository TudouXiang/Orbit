"""Exercise source upgrades offline, using only a temporary checkout."""
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from scripts import sync_sources as sync


class SourceUpgradeTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        root = patch.object(sync, 'ROOT', self.root)
        root.start()
        self.addCleanup(root.stop)
        self.old = self.root / 'plugin_test.go'
        self.old.write_bytes(b'package main\n\nfunc example() {}\n')
        self.stamp = self.root / '.orbit-sources.json'
        self.stamp.write_text(json.dumps({self.old.name: sync.digest(self.old.read_bytes())}))
        name = 'internal/orbit/' + self.old.name
        self.new = self.root / name
        self.new_data = b'package orbit\n\nfunc example() {}\n'
        self.files = {name: self.new_data}
        self.hashes = {name: sync.digest(self.new_data)}

    def assert_unchanged(self, **kwargs):
        def snapshot():
            return {p: p.read_bytes() for p in self.root.rglob('*') if p.is_file()}

        before = snapshot()
        with self.assertRaises(ValueError):
            sync.install(self.files, self.hashes, **kwargs)
        self.assertEqual(before, snapshot())

    def test_move_and_verify(self):
        self.assert_unchanged(check=True)
        sync.install(self.files, self.hashes)
        self.assertFalse(self.old.exists())
        self.assertEqual(self.new.read_bytes(), self.new_data)
        self.assertEqual(json.loads(self.stamp.read_text()), self.hashes)
        sync.install(self.files, self.hashes, check=True)

    def test_old_copy_still_fails_check_when_target_already_present(self):
        self.new.parent.mkdir(parents=True)
        self.new.write_bytes(self.new_data)
        self.assert_unchanged(check=True)

    def test_edited_copy_and_forged_stamp(self):
        self.old.write_bytes(self.new_data)
        self.assert_unchanged()
        self.old.write_bytes(b'package main\n// my changes\n')
        self.stamp.write_text(json.dumps({self.old.name: sync.digest(self.old.read_bytes())}))
        self.assert_unchanged()

    def test_edit_during_migration_is_preserved(self):
        replace = Path.replace

        def replace_then_edit(source, target):
            replace(source, target)
            self.old.write_bytes(b'changed during migration')

        with patch.object(Path, 'replace', replace_then_edit), self.assertRaises(ValueError):
            sync.install(self.files, self.hashes)
        self.assertEqual(self.old.read_bytes(), b'changed during migration')
        self.assertIn(self.old.name, json.loads(self.stamp.read_text()))

    def test_unrelated_obsolete_file_blocks_entire_upgrade(self):
        other = self.root / 'unrelated.go'
        other.write_bytes(self.old.read_bytes())
        prior = json.loads(self.stamp.read_text())
        prior[other.name] = prior[self.old.name]
        self.stamp.write_text(json.dumps(prior))
        self.assert_unchanged()

    def test_tracked_source_is_protected(self):
        (self.root / '.git').mkdir()
        with patch.object(sync, 'git', return_value=b'plugin_test.go\0'):
            self.assert_unchanged()

    def test_invalid_old_path(self):
        self.stamp.write_text(json.dumps({'../plugin_test.go': sync.digest(self.old.read_bytes())}))
        self.assert_unchanged()

    def test_redirected_old_file(self):
        # Creating actual symlinks requires special privileges on Windows.
        with patch.object(Path, 'is_symlink', lambda p: p == self.old):
            self.assert_unchanged()


if __name__ == '__main__':
    unittest.main()
