#!/usr/bin/env python3
"""Estado do serviço de cópia.

Não lê state.json. Não lê a área de transferência.
"""

import json
import os
import re
import subprocess
import sys
from datetime import datetime, timedelta

UNIT = "linkmyphone.service"
FRESH = timedelta(seconds=75)
_TIME = re.compile(r"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})([+-]\d{2}):?(\d{2})")


def service_running(state):
    # "activating" is the wait for the phone. The process is up and retrying.
    # Only "active" meant the panel said the copy was off during that wait.
    return state in ("active", "activating")


def service_active():
    result = subprocess.run(
        ["systemctl", "--user", "is-active", UNIT],
        capture_output=True,
        text=True,
    )
    return service_running(result.stdout.strip())


def _name_from_line(line):
    marker = "name="
    start = line.find(marker)
    if start < 0:
        return ""
    # O próximo campo começa na vírgula. Sem esse corte, um token na mesma
    # linha viraria o nome mostrado no painel.
    name = line[start + len(marker):].split(",", 1)[0].strip()
    if not name or "=" in name:
        return ""
    return name[:40]


def _time_from_line(line):
    match = _TIME.search(line)
    if not match:
        return None
    raw = f"{match.group(1)}{match.group(2)}:{match.group(3)}"
    try:
        return datetime.fromisoformat(raw)
    except ValueError:
        return None


def _kind_from_line(line):
    # "peer not answering" tem de vir antes de "peer answered".
    if "phone not answering" in line or "peer not answering" in line:
        return "silent"
    if "peer answered" in line or "PLATFORM session ready" in line:
        return "ready"
    if "session recovering" in line:
        return "recovering"
    if "peer online" in line:
        return "online"
    if "Stopped LinkMyPhone" in line or "Stopping LinkMyPhone" in line:
        return "down"
    return ""


def phone_from_journal(text, now=None):
    name = ""
    session = "down"
    seen = False
    misses = 0
    last_positive = None
    for line in text.splitlines():
        if "target selected" in line:
            found = _name_from_line(line)
            if found:
                name = found
        kind = _kind_from_line(line)
        if not kind:
            continue
        seen = True
        when = _time_from_line(line)
        if kind in ("ready", "online"):
            session = kind
            misses = 0
            last_positive = when
            continue
        if kind == "silent":
            misses += 1
            # Uma demora só não apaga o ponto. Duas seguidas apagam.
            if misses >= 2 or session not in ("ready", "online"):
                session = "silent"
            continue
        session = kind
        misses = 0
    if (
        now is not None
        and session in ("ready", "online")
        and last_positive is not None
        and now - last_positive > FRESH
    ):
        session = "silent"
    return name, session, seen


def features_path():
    base = os.environ.get("XDG_CONFIG_HOME") or os.path.join(os.path.expanduser("~"), ".config")
    return os.path.join(base, "linkmyphone", "features.json")


def sms_enabled(path=None):
    # features.json is the on/off switch. state.json is the account and is not opened.
    try:
        with open(path or features_path(), encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, json.JSONDecodeError):
        return False
    features = data.get("features") if isinstance(data, dict) else None
    if not isinstance(features, list):
        return False
    for item in features:
        if isinstance(item, dict) and item.get("id") == "linkmyphone.messages":
            return item.get("enabled") is True
    return False


def status_payload(journal_text, running, now=None, sms=False):
    name, session, seen = phone_from_journal(journal_text, now)
    if not running:
        session = "down"
    elif now is not None and not seen:
        session = "silent"
    return {"running": running, "phone": name, "session": session, "sms": bool(sms)}


def read_status():
    journal = subprocess.run(
        [
            "journalctl",
            "--user",
            "-u",
            UNIT,
            "--since",
            "3 min ago",
            "--no-pager",
            "-o",
            "short-iso",
        ],
        capture_output=True,
        text=True,
    )
    name_line = subprocess.run(
        [
            "journalctl",
            "--user",
            "-u",
            UNIT,
            "-g",
            "target selected",
            "-n",
            "1",
            "--no-pager",
            "-o",
            "cat",
        ],
        capture_output=True,
        text=True,
    )
    now = datetime.now().astimezone()
    return status_payload(
        journal.stdout + "\n" + name_line.stdout,
        service_active(),
        now,
        sms_enabled(),
    )


def main():
    payload = read_status()
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
