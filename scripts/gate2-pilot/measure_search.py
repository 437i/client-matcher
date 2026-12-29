#!/usr/bin/env python3
"""Замер интерактивного поиска: N последовательных запросов, p50/p95/p99.

Печатает только числа: число запросов, перцентили времени ответа (мс),
распределение HTTP-статусов. Строка поиска не выводится.
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request


def percentile(values, p):
    ordered = sorted(values)
    if not ordered:
        return 0.0
    index = max(0, min(len(ordered) - 1, int(round((p / 100) * (len(ordered) - 1)))))
    return round(ordered[index], 1)


def main():
    base = os.environ.get("APP_URL", "").rstrip("/")
    query = os.environ.get("SEARCH_QUERY", "")
    if not base or not query:
        print("APP_URL and SEARCH_QUERY must be set", file=sys.stderr)
        return 2
    count = int(os.environ.get("N", "50"))
    pause = float(os.environ.get("PAUSE", "0.2"))
    url = base + "/api/v1/crm-clients/search"
    payload = json.dumps({"mode": "name", "query": query}).encode()

    times, statuses = [], {}
    for _ in range(count):
        request = urllib.request.Request(
            url, data=payload, headers={"Content-Type": "application/json"}, method="POST",
        )
        started = time.perf_counter()
        try:
            with urllib.request.urlopen(request, timeout=20) as response:
                response.read()
                code = str(response.status)
        except urllib.error.HTTPError as err:
            code = str(err.code)
            err.read()
        except Exception:
            code = "connection_error"
        times.append((time.perf_counter() - started) * 1000)
        statuses[code] = statuses.get(code, 0) + 1
        time.sleep(pause)

    print(json.dumps({
        "n": count,
        "p50_ms": percentile(times, 50),
        "p95_ms": percentile(times, 95),
        "p99_ms": percentile(times, 99),
        "statuses": statuses,
    }, ensure_ascii=False, indent=1))
    return 0


if __name__ == "__main__":
    sys.exit(main())
