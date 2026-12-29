#!/usr/bin/env python3
"""Полная выгрузка сущности Bitrix24 135 (id, title, дата рождения) для эталона.

Печатает только агрегаты. Файл выгрузки содержит ПДн: держите его с правами 0600
в tmpfs и удалите после прогона.
"""
import json
import os
import sys
import time
import urllib.parse
import urllib.request

FIELD_BIRTHDAY = "ufCrm7_1656048422"
ENTITY = "135"
SLEEP_BETWEEN_PAGES = 0.3


def main() -> int:
    webhook = os.environ.get("BITRIX_WEBHOOK", "").rstrip("/")
    if not webhook:
        print("BITRIX_WEBHOOK is not set (используйте $WEBHOOK_URL)", file=sys.stderr)
        return 2
    if len(sys.argv) != 2:
        print("usage: export_entity.py <out.jsonl>", file=sys.stderr)
        return 2
    out = sys.argv[1]
    if os.path.exists(out):
        print("refusing to overwrite %s" % out, file=sys.stderr)
        return 2

    params = {"entityTypeId": ENTITY, "order[id]": "ASC"}
    for i, field in enumerate(("id", "title", FIELD_BIRTHDAY)):
        params["select[%d]" % i] = field

    start, pages, rows, with_birthday = 0, 0, 0, 0
    total = None
    with open(out, "w", encoding="utf-8") as fh:
        os.chmod(out, 0o600)
        while True:
            page = dict(params)
            if start:
                page["start"] = str(start)
            request = urllib.request.Request(
                webhook + "/crm.item.list.json",
                data=urllib.parse.urlencode(page).encode(),
                method="POST",
            )
            with urllib.request.urlopen(request, timeout=30) as response:
                body = json.load(response)
            if "error" in body:
                print("api error: %s %s" % (body["error"], body.get("error_description", "")), file=sys.stderr)
                return 1
            result = body.get("result") or {}
            items = result.get("items") or []
            if total is None:
                total = result.get("total")
            for item in items:
                birthday = item.get(FIELD_BIRTHDAY)
                if birthday:
                    with_birthday += 1
                fh.write(json.dumps({
                    "id": item.get("id"),
                    "title": item.get("title") or "",
                    "birthday": birthday,
                }, ensure_ascii=False) + "\n")
            rows += len(items)
            pages += 1
            next_start = body.get("next")
            if next_start is None:
                break
            start = int(next_start)
            time.sleep(SLEEP_BETWEEN_PAGES)

    print(json.dumps({
        "pages": pages,
        "rows": rows,
        "with_birthday": with_birthday,
        "total": total,
        "sleep_seconds": SLEEP_BETWEEN_PAGES,
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
