#!/usr/bin/env python3
"""Проверка приватного aliases.json перед прогоном.

Проверяет: ровно 30 записей, положительный site_id без ведущих нулей,
непустую фамилию, дату YYYY-MM-DD, уникальность site_id.
Печатает только агрегаты; фамилии, ID и даты не выводятся.
"""
import datetime
import json
import sys


def main():
    if len(sys.argv) != 2:
        print("usage: validate_aliases.py <aliases.json>", file=sys.stderr)
        return 2
    path = sys.argv[1]
    try:
        with open(path, encoding="utf-8") as fh:
            aliases = json.load(fh)
    except Exception as exc:
        print(json.dumps({"ok": False, "error": "cannot read: %s" % exc}))
        return 1
    if not isinstance(aliases, dict):
        print(json.dumps({"ok": False, "error": "not an object"}))
        return 1

    problems, site_ids = [], set()
    for alias, meta in aliases.items():
        if not alias.startswith("A") or not alias[1:].isdigit():
            problems.append("%s: bad alias name" % alias)
            continue
        if not isinstance(meta, dict):
            problems.append("%s: not an object" % alias)
            continue
        site_id = str(meta.get("site_id", ""))
        surname = meta.get("surname")
        day = meta.get("day")
        if not site_id.isdigit() or site_id.startswith("0"):
            problems.append("%s: bad site_id" % alias)
        elif site_id in site_ids:
            problems.append("%s: duplicate site_id" % alias)
        else:
            site_ids.add(site_id)
        if not isinstance(surname, str) or not surname.strip():
            problems.append("%s: empty surname" % alias)
        if not isinstance(day, str) or len(day) != 10:
            problems.append("%s: bad day format" % alias)
        else:
            try:
                datetime.date.fromisoformat(day)
            except Exception:
                problems.append("%s: invalid day" % alias)

    ok = not problems and len(aliases) == 30
    print(json.dumps({
        "ok": ok,
        "aliases": len(aliases),
        "unique_site_ids": len(site_ids),
        "problems": problems[:20],
        "problems_total": len(problems),
    }, ensure_ascii=False, indent=1))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
