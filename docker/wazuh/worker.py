"""At-least-once metadata spool delivery using the existing Go event bridge."""
import datetime
import heapq
import stat
import json
import os
from pathlib import Path
import subprocess
import time

PENDING = Path('/scarlet-spool/pending')
STATE = Path('/scarlet-spool/delivery-state.json')


def read_event(path):
    flags = os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW
    with os.fdopen(os.open(path, flags), 'rb') as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077 or info.st_size > 16384:
            raise ValueError('untrusted projection file')
        body = stream.read(16385)
    if len(body) > 16384:
        raise ValueError('projection exceeds platform metadata limit')
    event = json.loads(body)
    if not isinstance(event, dict) or event.get('outcome') not in ('observed', 'cleared'):
        raise ValueError('invalid projection')
    measured = datetime.datetime.fromisoformat(event['observedAt'].replace('Z', '+00:00'))
    if measured.tzinfo is None:
        raise ValueError('measurement lacks timezone')
    return measured, event, body


def pending_files():
    return heapq.nsmallest(50, (path for path in PENDING.iterdir() if path.suffix == '.json'),
                           key=lambda path: (read_event(path)[0], path.name))


def main():
    next_beat = 0
    previous = None
    while True:
        status = 'listening'
        try:
            # A missing or inaccessible spool is not an empty healthy queue.
            for path in pending_files():
                _, event, body = read_event(path)
                # A first healthy measurement is not evidence of remediating an
                # observed risk. Keep no fabricated cleared case in the platform.
                state = json.loads(STATE.read_text()) if STATE.exists() else {'observed': False}
                if event['outcome'] == 'cleared' and not state['observed']:
                    path.unlink()
                    continue
                done = subprocess.run(['scarlet-event-bridge', '-url', 'http://app:8080', '-local', '-format', 'normalized'], input=body,
                                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=35, check=False)
                if done.returncode != 0:
                    status = 'blocked'
                    print('platform delivery pending; metadata retained', flush=True)
                    break
                if event['outcome'] == 'observed' and not state['observed']:
                    temporary = STATE.with_suffix('.tmp')
                    with temporary.open('w') as stream:
                        json.dump({'observed': True}, stream)
                        stream.flush()
                        os.fsync(stream.fileno())
                    temporary.replace(STATE)
                    directory = os.open(STATE.parent, os.O_DIRECTORY)
                    try:
                        os.fsync(directory)
                    finally:
                        os.close(directory)
                path.unlink()
        except (OSError, ValueError, KeyError, TypeError, AttributeError, RecursionError, subprocess.TimeoutExpired):
            status = 'blocked'
            print('source queue or platform unavailable; pending metadata retained', flush=True)
        if time.monotonic() >= next_beat or previous != status:
            previous, next_beat = status, time.monotonic() + 60
            try:
                beat = subprocess.run(['scarlet-event-bridge', '-url', 'http://app:8080', '-local', '-listener-state', status],
                                      stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=6, check=False)
                if beat.returncode:
                    print('spool status unavailable', flush=True)
            except (OSError, subprocess.TimeoutExpired):
                print('spool status unavailable', flush=True)
        time.sleep(2)


if __name__ == '__main__':
    main()
