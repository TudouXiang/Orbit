#!/usr/bin/env python3
"""Assemble the exact plugin and SmartClash revisions used by Orbit."""
import argparse
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
LOCK = ROOT / 'scripts/sources.lock.json'
REPOS = {'plugins': 'Orbit-Plugins', 'smartclash': 'SmartClash'}
MARKER = '# Pinned build inputs from Orbit-Plugins and SmartClash (scripts/sync_sources.py)'
END = '# End pinned build inputs'


def git(folder, *args):
    cmd = ['git', '-C', str(folder), '-c', 'core.autocrlf=false', *args]
    return subprocess.check_output(cmd, timeout=180)


def fetch(folder, name, rev):
    git(folder, 'init', '-q', '--bare')
    url = 'https://github.com/TudouXiang/' + REPOS[name] + '.git'
    git(folder, 'fetch', '-q', '--no-tags', '--depth=1', url, rev)


def archive(folder, rev, *prefixes):
    raw = git(folder, 'archive', '--format=tar', rev, '--', *prefixes)
    files = {}
    with tarfile.open(fileobj=io.BytesIO(raw)) as src:
        for member in src:
            if member.isdir():
                continue
            if not member.isfile() or member.size > 8 * 1024 * 1024:
                raise ValueError('Unsupported source entry: ' + member.name)
            files[member.name] = src.extractfile(member).read()
    return files


def project(repo, folder, rev):
    if repo == 'plugins':
        data = archive(folder, rev, 'overlay')
        return {k.removeprefix('overlay/'): v for k, v in data.items()}
    data = archive(folder, rev, 'smartclash', 'web/smartclash.js', 'web/smartclash.css', 'web/mark.svg')
    data['web/sc-mark.svg'] = data.pop('web/mark.svg')
    for path in data:
        if path.endswith('.go'):
            data[path] = data[path].replace(b'"smartclash.app/smartclash/', b'"orbit/smartclash/')
    return data


def digest(data):
    return hashlib.sha256(data).hexdigest()


def destination(name):
    path = PurePosixPath(name)
    if (not re.fullmatch(r'[A-Za-z0-9_./-]+', name) or path.is_absolute()
            or path.as_posix() != name or not path.parts or '..' in path.parts
            or any(s.lower() == '.git' or s.endswith('.') for s in path.parts)
            or name.lower() in {'.orbit-sources.json', '.gitignore'}):
        raise ValueError('Invalid output path: ' + name)
    target = ROOT / path
    if target.resolve() != target or target.is_symlink():
        raise ValueError('Refusing redirected output: ' + name)
    return target


def local_match(hashes):
    stamp = ROOT / '.orbit-sources.json'
    if not stamp.is_file() or stamp.is_symlink() or json.loads(stamp.read_text('utf-8')) != hashes:
        return False
    for name, expected in hashes.items():
        target = destination(name)
        if not target.is_file() or digest(target.read_bytes()) != expected:
            return False
    return True


def moved_plugin(path, previous_hash, files):
    """Recognize only the root-to-internal/orbit move of generated Go files."""
    if path.parent != ROOT or path.suffix != '.go' or not path.is_file():
        return False
    new = files.get('internal/orbit/' + path.name)
    if new is None or path.stat().st_size > len(new):
        return False
    old = path.read_bytes()
    if digest(old) != previous_hash:
        return False
    if old.startswith(b'package main\n'):
        old = old.replace(b'package main\n', b'package orbit\n', 1)
    return old == new


def install(files, hashes, check=False):
    if {k: digest(v) for k, v in files.items()} != hashes:
        raise ValueError('Sources do not match scripts/sources.lock.json. Check the pinned revisions.')
    tracked = set(git(ROOT, 'ls-files', '-z').decode().lower().split('\0')) if (ROOT / '.git').exists() else set()
    if len({k.lower() for k in files}) != len(files):
        raise ValueError('Overlapping output paths on case-insensitive filesystems')
    stamp = ROOT / '.orbit-sources.json'
    if stamp.is_symlink():
        raise ValueError('Refusing redirected source stamp')
    prior = json.loads(stamp.read_text('utf-8')) if stamp.is_file() else {}
    writes, moved, conflicts = [], [], []
    for name, data in files.items():
        target = destination(name)
        if name.lower() in tracked:
            raise ValueError('Output conflicts with Orbit source: ' + name)
        if target.exists():
            current = digest(target.read_bytes())
            if current == hashes[name]:
                continue
            if current != prior.get(name):
                conflicts.append(name)
        writes.append((target, data))
    for name in sorted(set(prior) - set(hashes)):
        old = destination(name)
        if not old.exists():
            continue
        if check or name.lower() in tracked or not moved_plugin(old, prior[name], files):
            conflicts.append(name)
        else:
            moved.append(old)
    if conflicts:
        raise ValueError('Review local changes or obsolete outputs first: ' + ', '.join(conflicts))
    if check and writes:
        raise ValueError('Missing or stale files: ' + ', '.join(str(p.relative_to(ROOT)) for p, _ in writes))
    if not check:
        for path, data in writes:
            path.parent.mkdir(parents=True, exist_ok=True)
            with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
                temp = Path(f.name)
                f.write(data)
            try:
                temp.replace(path)
            finally:
                temp.unlink(missing_ok=True)
        # An editor might have saved an old file while replacements were written.
        for old in moved:
            if old.is_symlink() or not moved_plugin(old, prior[old.name], files):
                raise ValueError('Source changed during migration: ' + old.name)
        for old in moved:
            old.unlink()
        if prior != hashes:
            stamp.write_text(json.dumps(hashes, sort_keys=True), encoding='utf-8')
    print(f'Verified {len(files)} source files, {len(writes)} updated.')


def updated_ignore(names):
    old = (ROOT / '.gitignore').read_text('utf-8')
    before, start, block = old.partition(MARKER + '\n')
    _, end, after = block.partition(END + '\n')
    if not start or not end:
        raise ValueError('Missing pinned source markers in .gitignore')
    return before + start + ''.join('/' + name + '\n' for name in sorted(names)) + end + after


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for key in REPOS:
        p.add_argument('--' + key, type=Path, help='Local Git checkout containing the pinned commit')
    p.add_argument('--check', action='store_true', help='Verify the current output files without writing')
    p.add_argument('--update-lock', action='store_true', help='Pin both local HEADs and install their committed sources')
    p.add_argument('--if-needed', action='store_true', help='Reuse the installed sources if every digest still matches')
    args = p.parse_args()
    lock = json.loads(LOCK.read_text('utf-8'))
    if args.if_needed:
        if args.update_lock or args.check or args.plugins or args.smartclash:
            p.error('--if-needed cannot be combined with other options')
        if local_match(lock['files']):
            print('Verified installed source hashes.')
            return
    if args.update_lock:
        if args.check or not (args.plugins and args.smartclash):
            p.error('--update-lock requires --plugins and --smartclash, without --check')
        for key in REPOS:
            lock[key] = git(getattr(args, key), 'rev-parse', '--verify', 'HEAD').decode().strip()
    files = {}
    with tempfile.TemporaryDirectory(prefix='orbit-sources-') as tmp:
        for key in REPOS:
            folder = getattr(args, key)
            rev = lock[key]
            if not re.fullmatch('[a-f0-9]{40}', rev):
                raise ValueError('Invalid revision')
            if folder is None:
                folder = Path(tmp) / key
                folder.mkdir()
                fetch(folder, key, rev)
            source = project(key, folder, rev)
            if files.keys() & source.keys():
                raise ValueError('Overlapping plugin and SmartClash files')
            files.update(source)
    if args.update_lock:
        lock['files'] = {k: digest(files[k]) for k in sorted(files)}
        ignore = updated_ignore(files)
    install(files, lock['files'], args.check)
    if args.update_lock:
        (ROOT / '.gitignore').write_bytes(ignore.encode('utf-8'))
        LOCK.write_bytes((json.dumps(lock, indent=2) + '\n').encode('utf-8'))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        sys.exit(f'Cannot assemble Orbit: {exc}')
