#!/usr/bin/env python3
"""Сводка прогона 8.2: агрегаты, сравнение с эталоном, проверка порога p95.

Вход: каталог out/ с A*.stdout.json, reference.json, baseline.json, post.json,
опционально classes.json и runs.txt.
Выход: только числа и коды причин; ID, фамилии и даты не печатаются.
"""
import glob
import json
import os
import sys

THRESHOLD_PCT = 20.0
THRESHOLD_MS = 150.0


def percentile(values, p):
    ordered = sorted(values)
    if not ordered:
        return 0.0
    index = max(0, min(len(ordered) - 1, int(round((p / 100) * (len(ordered) - 1)))))
    return round(ordered[index], 1)


def load(path, default=None):
    try:
        with open(path, encoding="utf-8") as fh:
            return json.load(fh)
    except Exception:
        return default


def main():
    if len(sys.argv) < 2:
        print("usage: summarize.py <outdir> [reference.json] [baseline.json] [post.json] [classes.json]",
              file=sys.stderr)
        return 2
    outdir = sys.argv[1]
    reference = load(sys.argv[2], {}) if len(sys.argv) > 2 else {}
    baseline = load(sys.argv[3], {}) if len(sys.argv) > 3 else {}
    post = load(sys.argv[4], {}) if len(sys.argv) > 4 else {}
    classes = load(sys.argv[5], {}) if len(sys.argv) > 5 else {}

    rows, coverage_counts, reason_counts, plan_changed = [], {}, {}, 0
    duration_totals, pages_totals, branch_b_pages_totals, http_totals = [], [], [], []
    per_class = {}
    anomalies = []

    for path in sorted(glob.glob(os.path.join(outdir, "A*.stdout.json"))):
        alias = os.path.basename(path).split(".")[0]
        payload = load(path, {}) or {}
        diagnostic = payload.get("strict_diagnostic") or {}
        stages = diagnostic.get("stages") or []
        if diagnostic.get("plan_changed"):
            plan_changed += 1
        row = {"alias": alias, "overall": payload.get("overall_status"), "error": payload.get("error"),
               "stages": []}
        duration_sum = pages_sum = b_pages_sum = http_sum = 0
        for stage in stages:
            number = stage.get("stage", "?")
            coverage = stage.get("coverage", "?")
            reason = stage.get("reason", "")
            key = "%s/%s" % (coverage, reason) if reason else coverage
            coverage_counts[coverage] = coverage_counts.get(coverage, 0) + 1
            reason_counts[key] = reason_counts.get(key, 0) + 1
            duration_sum += int(stage.get("duration_ms") or 0)
            pages_sum += int(stage.get("pages_read") or 0)
            b_pages_sum += int(stage.get("branch_b_pages") or 0)
            http_sum += int(stage.get("http_attempts") or 0)
            row["stages"].append({
                "stage": number,
                "coverage": coverage,
                "reason": reason,
                "pages": stage.get("pages_read"),
                "branch_b_pages": stage.get("branch_b_pages"),
                "branch_a_records": stage.get("branch_a_records"),
                "branch_b_records": stage.get("branch_b_records"),
                "unique": stage.get("unique_records"),
                "eligible": stage.get("eligible_count"),
                "competing": stage.get("competing_count"),
                "predicates": stage.get("predicates_count"),
                "http_attempts": stage.get("http_attempts"),
                "duration_ms": stage.get("duration_ms"),
            })
        duration_totals.append(duration_sum)
        pages_totals.append(pages_sum)
        branch_b_pages_totals.append(b_pages_sum)
        http_totals.append(http_sum)

        expected = reference.get(alias)
        if expected:
            deltas = {}
            for stage in row["stages"]:
                deltas[stage["stage"]] = {
                    "surname_delta": (stage["branch_b_records"] or 0) - expected["surname_matches"],
                    "day_delta": (stage["branch_a_records"] or 0) - expected["day_matches"],
                    "union_delta": (stage["unique"] or 0) - expected["union"],
                }
            row["deltas"] = deltas
            worst = max(abs(v) for d in deltas.values() for v in d.values())
            if worst > 0:
                anomalies.append({"alias": alias, "worst_abs_delta": worst, "deltas": deltas})
        class_name = classes.get(alias)
        if class_name:
            bucket = per_class.setdefault(class_name, {"runs": 0, "complete": 0, "unknown": 0})
            bucket["runs"] += 1
            bucket["complete"] += sum(1 for s in row["stages"] if s["coverage"] == "complete")
            bucket["unknown"] += sum(1 for s in row["stages"] if s["coverage"] == "unknown")
        rows.append(row)

    threshold = None
    if baseline and post:
        base_p95 = float(baseline.get("p95_ms") or 0)
        post_p95 = float(post.get("p95_ms") or 0)
        delta_ms = round(post_p95 - base_p95, 1)
        delta_pct = round((delta_ms / base_p95) * 100, 1) if base_p95 else None
        errors = {k: v for k, v in (post.get("statuses") or {}).items() if k != "200"}
        threshold = {
            "baseline_p95_ms": base_p95,
            "post_p95_ms": post_p95,
            "delta_ms": delta_ms,
            "delta_pct": delta_pct,
            "limit_pct": THRESHOLD_PCT,
            "limit_ms": THRESHOLD_MS,
            "non_200": errors,
            "pass": (delta_pct is not None and delta_pct <= THRESHOLD_PCT
                     and delta_ms <= THRESHOLD_MS and not errors),
        }

    summary = {
        "runs": len(rows),
        "coverage": coverage_counts,
        "reason": reason_counts,
        "plan_changed": plan_changed,
        "pages": {"p50": percentile(pages_totals, 50), "p95": percentile(pages_totals, 95),
                  "p99": percentile(pages_totals, 99), "max": max(pages_totals or [0])},
        "branch_b_pages": {"p50": percentile(branch_b_pages_totals, 50),
                           "p95": percentile(branch_b_pages_totals, 95),
                           "p99": percentile(branch_b_pages_totals, 99)},
        "duration_ms": {"p50": percentile(duration_totals, 50), "p95": percentile(duration_totals, 95),
                        "p99": percentile(duration_totals, 99), "max": max(duration_totals or [0])},
        "http_attempts": {"p50": percentile(http_totals, 50), "p95": percentile(http_totals, 95),
                          "max": max(http_totals or [0])},
        "anomalies": anomalies,
        "per_class": per_class,
        "threshold": threshold,
        "rows": rows,
    }
    print(json.dumps(summary, ensure_ascii=False, indent=1))
    return 0


if __name__ == "__main__":
    sys.exit(main())
