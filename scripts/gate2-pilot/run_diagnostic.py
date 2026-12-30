#!/usr/bin/env python3
"""30 диагностических двойных проходов без записи по списку aliases.json.

Печатает по строке на псевдоним (exit и coverage), сохраняет stdout/stderr
в каталог out/ с правами 0600. Реальные фамилии, ID и даты не выводятся.
"""
import json
import os
import subprocess
import sys

PROFILE_TEMPLATE = {
    "rule_version": 1,
    "predicate_version": 1,
    "character_classes": ["cyrillic", "yo", "hyphen", "unicode_nfc"],
    "filter_semantics": {
        "substring": True,
        "or_logic": True,
        "case_insensitive": True,
        "unicode_normalized": True,
        "yo_equivalent": True,
        "hyphen_literal": True,
    },
    "entity_type_id": 135,
    "fields": {"id": "id", "title": "title", "birthday": "ufCrm7_1656048422"},
    "visibility": "owner_assumption_all",
    "review_condition": "reconfirm on platform, entity, fields, rights or predicate changes",
}


def build_profile():
    profile = json.loads(json.dumps(PROFILE_TEMPLATE))
    for key, env in (
        ("case_insensitive", "CONFIRM_CASE_INSENSITIVE"),
        ("unicode_normalized", "CONFIRM_UNICODE_NORMALIZED"),
        ("yo_equivalent", "CONFIRM_YO_EQUIVALENT"),
        ("hyphen_literal", "CONFIRM_HYPHEN_LITERAL"),
    ):
        profile["filter_semantics"][key] = os.environ.get(env, "true") == "true"
    profile["verified_at"] = os.environ["RUN_VERIFIED_AT"]
    profile["valid_until"] = os.environ["RUN_VALID_UNTIL"]
    return profile


def failure_note(stdout):
    try:
        payload = json.loads(stdout)
    except Exception:
        return ""
    parts = [str(payload.get("overall_status") or "?")]
    if payload.get("error"):
        parts.append(str(payload["error"]))
    if payload.get("parameter"):
        parts.append("parameter=" + str(payload["parameter"]))
    return " ".join(parts)


def main():
    if len(sys.argv) != 3:
        print("usage: run_diagnostic.py <aliases.json> <outdir>", file=sys.stderr)
        return 2
    aliases_path, outdir = sys.argv[1], sys.argv[2]
    binary = os.environ.get("DIAG_BIN", "./integration-diagnostic")
    for name in ("RUN_VERIFIED_AT", "RUN_VALID_UNTIL"):
        if not os.environ.get(name):
            print("%s is not set" % name, file=sys.stderr)
            return 2
    if not os.access(binary, os.X_OK):
        print("DIAG_BIN is not executable: %s" % binary, file=sys.stderr)
        return 2

    os.makedirs(outdir, exist_ok=True)
    os.chmod(outdir, 0o700)
    with open(aliases_path, encoding="utf-8") as fh:
        aliases = json.load(fh)
    if len(aliases) != 30:
        print("expected 30 aliases, got %d" % len(aliases), file=sys.stderr)
        return 2
    profile = build_profile()

    incomplete = 0
    for alias in sorted(aliases, key=lambda a: int(a[1:])):
        meta = aliases[alias]
        payload = {"site_id": str(meta["site_id"]), "profile": profile}
        input_path = os.path.join(outdir, alias + ".input.json")
        with open(input_path, "w", encoding="utf-8") as fh:
            os.chmod(input_path, 0o600)
            json.dump(payload, fh)
        result = subprocess.run(
            [binary, "--only", "strict-verification-diagnostic", "--input", input_path],
            capture_output=True, text=True,
        )
        for suffix, data in ((".stdout.json", result.stdout), (".stderr.log", result.stderr)):
            path = os.path.join(outdir, alias + suffix)
            with open(path, "w", encoding="utf-8") as fh:
                os.chmod(path, 0o600)
                fh.write(data)
        coverage = ""
        try:
            parsed = json.loads(result.stdout)
            stages = (parsed.get("strict_diagnostic") or {}).get("stages") or []
            coverage = ",".join(stage.get("coverage", "?") for stage in stages)
        except Exception:
            pass
        note = ""
        if result.returncode == 1:
            incomplete += 1
            note = failure_note(result.stdout)
        elif result.returncode != 0:
            note = failure_note(result.stdout)
        print(("%s exit=%d coverage=%s %s" % (alias, result.returncode, coverage, note)).rstrip())
        if result.returncode == 2:
            print("BLOCKED на %s: ошибка входа или конфигурации. Смотрите out/%s.stdout.json "
                  "и переменную из parameter; прогон остановлен." % (alias, alias), file=sys.stderr)
            return 2
        if result.returncode not in (0, 1, 2):
            print("неожиданный код %d на %s; прогон остановлен." % (result.returncode, alias), file=sys.stderr)
            return 1
    print("runs=%d incomplete=%d" % (len(aliases), incomplete))
    return 0


if __name__ == "__main__":
    sys.exit(main())
