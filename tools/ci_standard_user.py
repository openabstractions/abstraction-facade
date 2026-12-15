"""Runs Go tests as a standard local user on a hosted Windows runner.

py -3.12 scripts/ci_standard_user.py --module DIR --package PATTERN [--package ...] [--run REGEX] --deadline SECONDS [--plan]

Hosted Windows runners run jobs as an elevated administrator, and boxes, archive installs and exclusive-handle tests
skip there. This step creates a standard local user with a random password that lives only in this process, grants
it the checkout and the Go caches, runs `go test -json` for the named packages through a one-time scheduled task in
that user's logon with this job's Go toolchain and Go settings, then removes the task and the user. --run limits the
run to the tests that skip under elevation. It fails when any test fails or skips, or when nothing passed.
--plan prints the commands with the password masked and changes nothing.
"""
import argparse
import json
import os
import secrets
import shutil
import string
import subprocess
import sys
import tempfile
import time
from pathlib import Path

USER = 'oa-ci-standard'
TASK = 'oa-ci-standard-go-test'


def password():
    """Twenty random characters with every class Windows' complexity rule asks for."""
    pick = secrets.choice
    chars = [pick(string.ascii_uppercase), pick(string.ascii_lowercase), pick(string.digits), pick('!#%+-=')]
    chars += [pick(string.ascii_letters + string.digits) for _ in range(16)]
    secrets.SystemRandom().shuffle(chars)
    return ''.join(chars)


def setup_commands(secret, grants, readable=()):
    commands = [['net', 'user', USER, secret, '/add', '/passwordchg:no']]
    commands += [['icacls', str(path), '/grant', f'{USER}:(OI)(CI)M', '/T', '/Q'] for path in grants]
    commands += [['icacls', str(path), '/grant', f'{USER}:(OI)(CI)RX', '/T', '/Q'] for path in readable]
    return commands


# The Go settings the standard user's run takes from this job.
GO_SETTINGS = ('GOROOT', 'GOCACHE', 'GOMODCACHE', 'GOWORK', 'GOFLAGS', 'GOTOOLCHAIN')


def task_commands(secret, script):
    return [['schtasks', '/create', '/tn', TASK, '/tr', f'cmd /c "{script}"', '/ru', USER, '/rp', secret,
             '/sc', 'once', '/st', '00:00', '/rl', 'LIMITED', '/f'],
            ['schtasks', '/run', '/tn', TASK]]


def cleanup_commands():
    return [['schtasks', '/delete', '/tn', TASK, '/f'], ['net', 'user', USER, '/delete']]


def test_script(module, packages, out, go='go', settings=None, run=None):
    pkgs = ' '.join(packages)
    lines = ['@echo off'] + [f'set "{k}={v}"' for k, v in sorted((settings or {}).items())]
    selected = f' -run "{run}"' if run else ''
    lines += [f'cd /d "{module}"', f'"{go}" test -count=1 -json{selected} {pkgs} > "{out}" 2>&1',
              f'echo %ERRORLEVEL% > "{out}.exit"']
    return '\r\n'.join(lines) + '\r\n'


def verdict(lines):
    """(ok, summary) from go test -json lines: every test passed, none skipped or failed, at least one passed."""
    passed, skipped, failed = [], [], []
    for line in lines:
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if not event.get('Test'):
            if event.get('Action') == 'fail':
                failed.append(event.get('Package', '?'))
            continue
        name = f"{event.get('Package', '?')}.{event['Test']}"
        {'pass': passed, 'skip': skipped, 'fail': failed}.get(event.get('Action'), []).append(name)
    ok = bool(passed) and not skipped and not failed
    return ok, {'passed': len(passed), 'skipped': skipped, 'failed': failed}


def masked(command, secret):
    return ' '.join('***' if part == secret else part for part in command)


def run(command, secret, check=True):
    print('>', masked(command, secret), flush=True)
    result = subprocess.run(command, capture_output=True, text=True)
    if check and result.returncode:
        raise SystemExit(f'{command[0]} exited {result.returncode}: {result.stderr.strip()}')
    return result


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument('--module', required=True)
    parser.add_argument('--package', action='append', required=True)
    parser.add_argument('--run', help='go test -run regex: the tests that skip under elevation')
    parser.add_argument('--deadline', type=float, required=True, help='seconds the caller gives the tests')
    parser.add_argument('--plan', action='store_true')
    args = parser.parse_args(argv)
    if not args.plan and os.environ.get('GITHUB_ACTIONS') != 'true':
        raise SystemExit('ci_standard_user.py creates a Windows account and runs only on a GitHub Actions runner; --plan prints its commands')
    module = Path(args.module).resolve()
    go = shutil.which('go') or 'go'
    values = subprocess.run([go, 'env', *GO_SETTINGS], capture_output=True, text=True).stdout.splitlines()
    settings = {k: v for k, v in zip(GO_SETTINGS, values) if v}
    work = Path(tempfile.mkdtemp(prefix='oa-ci-standard-'))
    grants = [module, work] + [Path(settings[k]) for k in ('GOCACHE', 'GOMODCACHE') if k in settings]
    readable = [Path(settings['GOROOT'])] if 'GOROOT' in settings else []
    out = work / 'go-test.json'
    script = work / 'run.cmd'
    secret = password()
    steps = setup_commands(secret, grants, readable) + task_commands(secret, script)
    if args.plan:
        for command in steps + cleanup_commands():
            print(masked(command, secret))
        return 0
    script.write_text(test_script(module, args.package, out, go, settings, args.run), encoding='utf-8')
    try:
        for command in steps:
            run(command, secret)
        end = time.monotonic() + args.deadline
        while not Path(f'{out}.exit').exists():
            if time.monotonic() > end:
                raise SystemExit(f'go test as {USER} did not finish within {args.deadline} s')
            time.sleep(min(5, max(0.1, end - time.monotonic())))
    finally:
        for command in cleanup_commands():
            run(command, secret, check=False)
    ok, summary = verdict(out.read_text(encoding='utf-8', errors='replace').splitlines())
    print(json.dumps(summary, indent=1))
    return 0 if ok else 1


if __name__ == '__main__':
    sys.exit(main())
