#!/usr/bin/env python3
"""Сводка стенда 8.4: summary.json только с агрегатами и статусами контролей.

Читает приватный каталог прогона (K*.stdout.json, runs.json), сравнивает
наблюдаемые стадии с ожиданиями корпуса и считает расхождения с независимым
эталоном. Фамилии, заголовки и ID в summary.json не попадают.
"""
import argparse
import json
import os
import sys

import corpus as corpus_mod

STAGE_FIELDS = [
    "mode",
    "coverage",
    "reason",
    "classification_reason",
    "rule_version",
    "predicate_version",
    "predicates_count",
    "pages_read",
    "records_examined",
    "unique_records",
    "duplicate_rows",
    "eligible_count",
    "competing_count",
    "http_attempts",
    "http_failures",
    "branch_a_pages",
    "branch_a_records",
    "branch_b_pages",
    "branch_b_records",
]


def _read_json(path):
    try:
        with open(path, encoding="utf-8") as handle:
            return json.load(handle)
    except Exception:
        return None


def _extract_stages(payload):
    result = {"initial": None, "final": None}
    if not isinstance(payload, dict):
        return result, None
    strict = payload.get("strict_diagnostic")
    if not isinstance(strict, dict):
        return result, None
    stages = strict.get("stages")
    if not isinstance(stages, list):
        return result, None
    for stage in stages:
        if not isinstance(stage, dict):
            continue
        name = stage.get("stage")
        if name not in ("initial", "final"):
            continue
        result[name] = {field: stage.get(field) for field in STAGE_FIELDS}
    return result, strict.get("plan_changed")


def _compare_expected(expected, observed, exit_code, payload, plan_changed):
    mismatches = []
    if payload is None:
        return ["stdout_missing_or_invalid"]
    if exit_code is None:
        mismatches.append("exit_code: missing")
    elif exit_code != expected["exit_code"]:
        mismatches.append(
            "exit_code: expected=%s observed=%s" % (expected["exit_code"], exit_code)
        )
    overall = payload.get("overall_status")
    if overall != expected["overall_status"]:
        mismatches.append(
            "overall_status: expected=%s observed=%s"
            % (expected["overall_status"], overall)
        )
    if plan_changed != expected["plan_changed"]:
        mismatches.append(
            "plan_changed: expected=%s observed=%s"
            % (expected["plan_changed"], plan_changed)
        )
    for stage_name in ("initial", "final"):
        want = expected[stage_name]
        got = observed.get(stage_name)
        if got is None:
            mismatches.append("%s: stage missing" % stage_name)
            continue
        for field, value in want.items():
            if got.get(field) != value:
                mismatches.append(
                    "%s.%s: expected=%s observed=%s"
                    % (stage_name, field, value, got.get(field))
                )
    return mismatches


def build_entry(family, corpus, outdir, exit_codes):
    control = family["control"]
    expected = family["expected"]
    payload = _read_json(os.path.join(outdir, control + ".stdout.json"))
    exit_code = exit_codes.get(control)
    observed, plan_changed = _extract_stages(payload)
    mismatches = _compare_expected(expected, observed, exit_code, payload, plan_changed)
    reference = corpus_mod.reference_counts(corpus, family)
    initial = observed.get("initial") or {}

    def delta(field):
        if field not in initial or initial.get(field) is None:
            return None
        return initial.get(field) - reference.get(field)

    deltas = {
        "unique_records_minus_reference_surname": (
            None if "unique_records" not in initial or initial.get("unique_records") is None
            else initial["unique_records"] - reference["surname_matches"]
        ),
        "branch_b_records_minus_reference_surname": (
            None if "branch_b_records" not in initial or initial.get("branch_b_records") is None
            else initial["branch_b_records"] - reference["surname_matches"]
        ),
        "branch_a_records_minus_reference_day": (
            None if "branch_a_records" not in initial or initial.get("branch_a_records") is None
            else initial["branch_a_records"] - reference["day_matches"]
        ),
    }

    entry = {
        "control": control,
        "kind": family.get("kind", "assert"),
        "exit_code": exit_code,
        "overall_status": payload.get("overall_status") if isinstance(payload, dict) else None,
        "plan_changed": plan_changed,
        "observed": observed,
        "expected": {
            "exit_code": expected["exit_code"],
            "overall_status": expected["overall_status"],
            "plan_changed": expected["plan_changed"],
            "initial": expected["initial"],
            "final": expected["final"],
        },
        "reference": reference,
        "deltas": deltas,
        "mismatches": mismatches,
    }

    if family.get("kind") == "observation":
        observation = family.get("observation") or {}
        expected_delta = observation.get("delta_unique_vs_reference_surname")
        expected_competing = observation.get("expected_visible_competing_count")
        observed_delta = deltas.get("unique_records_minus_reference_surname")
        observed_competing = initial.get("competing_count")
        observation_matched = (
            observed_delta == expected_delta and observed_competing == expected_competing
        )
        entry["observation"] = {
            "expected_delta_unique_vs_reference_surname": expected_delta,
            "observed_delta_unique_vs_reference_surname": observed_delta,
            "expected_visible_competing_count": expected_competing,
            "observed_visible_competing_count": observed_competing,
            "matched": observation_matched,
        }
        entry["matched"] = (payload is not None) and (not mismatches) and observation_matched
        entry["status"] = "observation" if payload is not None else "fail"
    else:
        entry["matched"] = (payload is not None) and (not mismatches)
        entry["status"] = "pass" if entry["matched"] else "fail"
    return entry


def summarize(outdir):
    corpus = corpus_mod.build_corpus()
    runs = _read_json(os.path.join(outdir, "runs.json")) or {}
    exit_codes = runs.get("controls") if isinstance(runs, dict) else {}
    if not isinstance(exit_codes, dict):
        exit_codes = {}
    controls = []
    for family in corpus["families"]:
        controls.append(build_entry(family, corpus, outdir, exit_codes))
    totals = {
        "controls": len(controls),
        "pass": sum(1 for item in controls if item["status"] == "pass"),
        "fail": sum(1 for item in controls if item["status"] == "fail"),
        "observation": sum(1 for item in controls if item["status"] == "observation"),
        "observation_unmatched": sum(
            1 for item in controls
            if item["status"] == "observation" and not item.get("matched")
        ),
    }
    summary = {
        "stand": "crm-strict-verification-stand-8.4",
        "aggregates_only": True,
        "totals": totals,
        "controls": controls,
    }
    path = os.path.join(outdir, "summary.json")
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    fd = os.open(path, flags, 0o600)
    try:
        os.chmod(path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            fd = None
            json.dump(summary, handle, ensure_ascii=True, sort_keys=True, indent=2)
            handle.write("\n")
    finally:
        if fd is not None:
            os.close(fd)
    return summary


def print_summary(summary):
    for item in summary["controls"]:
        initial = (item.get("observed") or {}).get("initial") or {}
        final = (item.get("observed") or {}).get("final") or {}
        print(
            "%s status=%s matched=%s coverage=%s,%s eligible=%s,%s competing=%s,%s http_attempts=%s,%s"
            % (
                item["control"],
                item["status"],
                "yes" if item.get("matched") else "no",
                initial.get("coverage"),
                final.get("coverage"),
                initial.get("eligible_count"),
                final.get("eligible_count"),
                initial.get("competing_count"),
                final.get("competing_count"),
                initial.get("http_attempts"),
                final.get("http_attempts"),
            )
        )
    totals = summary["totals"]
    print(
        "controls=%d pass=%d fail=%d observation=%d observation_unmatched=%d"
        % (
            totals["controls"],
            totals["pass"],
            totals["fail"],
            totals["observation"],
            totals.get("observation_unmatched", 0),
        )
    )


def main():
    parser = argparse.ArgumentParser(description="Сформировать summary.json стенда 8.4 (только агрегаты).")
    parser.add_argument("outdir", help="каталог прогона run_controls.py")
    parser.add_argument("--quiet", action="store_true")
    args = parser.parse_args()
    if not os.path.isdir(args.outdir):
        print("outdir does not exist: %s" % args.outdir, file=sys.stderr)
        return 2
    summary = summarize(args.outdir)
    if not args.quiet:
        print_summary(summary)
    totals = summary["totals"]
    return 1 if totals["fail"] or totals.get("observation_unmatched") else 0


if __name__ == "__main__":
    sys.exit(main())
