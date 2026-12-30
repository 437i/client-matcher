#!/usr/bin/env python3
"""Прогон контролей стенда 8.4 через integration-diagnostic.

Режим --prepare-only только собирает приватные входные файлы (0600) и
portal dataset. Обычный режим проверяет окружение, поднимает fake-портал на
127.0.0.1:8081 (или использует внешний), запускает диагностический CLI по
каждому контролю, сохраняет stdout/stderr в 0600 и формирует summary.json с
агрегатами. Фамилии, заголовки и ID не печатаются.
"""
import argparse
import json
import os
import socket
import subprocess
import sys
import time

import corpus as corpus_mod
import summarize_stand

# Семантика синтетического портала фиксирована: подстрока без учёта регистра
# после NFC, ё и дефис сравниваются буквально (yo_equivalent=false,
# hyphen_literal=true). Подтверждения из env не читаются, чтобы профиль не
# разошёлся с фактическим fake-порталом.
PROFILE_TEMPLATE = {
    "rule_version": 1,
    "predicate_version": 1,
    "character_classes": ["cyrillic", "yo", "hyphen", "unicode_nfc"],
    "filter_semantics": {
        "substring": True,
        "or_logic": True,
        "case_insensitive": True,
        "unicode_normalized": True,
        "yo_equivalent": False,
        "hyphen_literal": True,
    },
    "entity_type_id": 135,
    "fields": {"id": "id", "title": "title", "birthday": "ufCrm7_1656048422"},
    "visibility": "owner_assumption_all",
    "review_condition": "reconfirm on platform, entity, fields, rights or predicate changes",
}

# productionPoolConfig в диагностическом CLI запрещает любые PG*-переменные.
FORBIDDEN_PG_ENV = (
    "PGHOST", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD", "PGPASSFILE",
    "PGAPPNAME", "PGCONNECT_TIMEOUT", "PGSSLMODE", "PGSSLKEY", "PGSSLCERT",
    "PGSSLCERTMODE", "PGSSLSNI", "PGSSLROOTCERT", "PGSSLPASSWORD",
    "PGSSLNEGOTIATION", "PGTARGETSESSIONATTRS", "PGSERVICE", "PGSERVICEFILE",
    "PGTZ", "PGOPTIONS", "PGMINPROTOCOLVERSION", "PGMAXPROTOCOLVERSION",
    "PGCHANNELBINDING", "PGREQUIREAUTH",
)

REQUIRED_ENV = (
    "SITE_NAME",
    "SITE_USER",
    "SITE_PASSWORD",
    "OD_NAME",
    "OD_USER",
    "OD_PASSWORD",
)


def build_profile():
    profile = json.loads(json.dumps(PROFILE_TEMPLATE))
    profile["verified_at"] = os.environ["RUN_VERIFIED_AT"]
    profile["valid_until"] = os.environ["RUN_VALID_UNTIL"]
    return profile


def _write_private(path, data):
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    fd = os.open(path, flags, 0o600)
    try:
        os.chmod(path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            fd = None
            if isinstance(data, str):
                handle.write(data)
            else:
                json.dump(data, handle, ensure_ascii=True, sort_keys=True)
    finally:
        if fd is not None:
            os.close(fd)


def check_profile_env():
    errors = []
    for name in ("RUN_VERIFIED_AT", "RUN_VALID_UNTIL"):
        if not os.environ.get(name):
            errors.append("%s is not set" % name)
    return errors


def check_run_env():
    errors = check_profile_env()
    binary = os.environ.get("DIAG_BIN", "./integration-diagnostic")
    if not os.access(binary, os.X_OK):
        errors.append("DIAG_BIN is not executable")
    if os.environ.get("WEBHOOK_URL") != "http://127.0.0.1:8081/":
        errors.append("WEBHOOK_URL must be http://127.0.0.1:8081/")
    for name, value in (
        ("CRM_SOURCE", "bitrix24"),
        ("SITE_SOURCE", "postgres"),
        ("DB_TRANSPORT", "production-direct"),
    ):
        if os.environ.get(name) != value:
            errors.append("%s has unexpected value" % name)
    for name, value in (
        ("SITE_HOST", "127.0.0.1"),
        ("SITE_PORT", "6432"),
        ("OD_HOST", "127.0.0.1"),
        ("OD_PORT", "15433"),
    ):
        if os.environ.get(name) != value:
            errors.append("%s must be %s" % (name, value))
    auto_link = os.environ.get("AUTO_LINK_ENABLED")
    if auto_link not in (None, "false"):
        errors.append("AUTO_LINK_ENABLED must be false")
    for name in REQUIRED_ENV:
        if not os.environ.get(name):
            errors.append("%s is not set" % name)
    for name in FORBIDDEN_PG_ENV:
        if name in os.environ:
            errors.append("%s must be unset for production-direct diagnostic" % name)
    return errors


def prepare(outdir):
    corpus = corpus_mod.build_corpus()
    dataset = corpus_mod.portal_dataset(corpus)
    profile = build_profile()
    _write_private(os.path.join(outdir, "portal_corpus.json"), dataset)
    for family in corpus["families"]:
        control = family["control"]
        payload = {
            "site_id": str(family["site"]["id"]),
            "profile": profile,
        }
        _write_private(os.path.join(outdir, control + ".input.json"), payload)
    return corpus


def _port_open(host, port):
    try:
        with socket.create_connection((host, port), timeout=0.2):
            return True
    except OSError:
        return False


def start_portal(outdir, host="127.0.0.1", port=8081):
    if _port_open(host, port):
        raise RuntimeError("port %d is already in use" % port)
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "fake_portal.py")
    log_path = os.path.join(outdir, "portal.stderr.log")
    fd = os.open(log_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    os.chmod(log_path, 0o600)
    log_handle = os.fdopen(fd, "w", encoding="utf-8")
    process = subprocess.Popen(
        [
            sys.executable,
            script,
            "--corpus",
            os.path.join(outdir, "portal_corpus.json"),
            "--host",
            host,
            "--port",
            str(port),
        ],
        stdout=subprocess.DEVNULL,
        stderr=log_handle,
        env=dict(os.environ, PYTHONDONTWRITEBYTECODE="1"),
    )
    deadline = time.time() + 5.0
    while time.time() < deadline:
        if process.poll() is not None:
            log_handle.close()
            raise RuntimeError("fake portal exited early with code %d" % process.returncode)
        if _port_open(host, port):
            return process, log_handle
        time.sleep(0.05)
    process.terminate()
    try:
        process.wait(timeout=2)
    except subprocess.TimeoutExpired:
        process.kill()
    log_handle.close()
    raise RuntimeError("fake portal did not start on %s:%d" % (host, port))


def stop_portal(process, log_handle):
    if process is not None:
        process.terminate()
        try:
            process.wait(timeout=2)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=2)
    if log_handle is not None:
        log_handle.close()


def run_controls(outdir, external_portal=False):
    corpus = corpus_mod.build_corpus()
    binary = os.environ.get("DIAG_BIN", "./integration-diagnostic")
    process = None
    log_handle = None
    if not external_portal:
        process, log_handle = start_portal(outdir)
    else:
        if not _port_open("127.0.0.1", 8081):
            raise RuntimeError("external portal is not listening on 127.0.0.1:8081")

    exit_codes = {}
    stop_code = 0
    try:
        for family in corpus["families"]:
            control = family["control"]
            input_path = os.path.join(outdir, control + ".input.json")
            result = subprocess.run(
                [binary, "--only", "strict-verification-diagnostic", "--input", input_path],
                capture_output=True,
                text=True,
            )
            _write_private(os.path.join(outdir, control + ".stdout.json"), result.stdout)
            _write_private(os.path.join(outdir, control + ".stderr.log"), result.stderr)
            exit_codes[control] = result.returncode
            _write_private(
                os.path.join(outdir, "runs.json"),
                {"controls": exit_codes},
            )
            print("%s exit=%d" % (control, result.returncode))
            if result.returncode == 2:
                print("BLOCKED на %s: ошибка входа или конфигурации." % control, file=sys.stderr)
                stop_code = 2
                break
            if result.returncode not in (0, 1):
                print("неожиданный код %d на %s" % (result.returncode, control), file=sys.stderr)
                stop_code = 1
                break
    finally:
        stop_portal(process, log_handle)

    summary = summarize_stand.summarize(outdir)
    summarize_stand.print_summary(summary)
    if stop_code:
        return stop_code
    totals = summary["totals"]
    return 1 if totals["fail"] or totals.get("observation_unmatched") else 0


def main():
    parser = argparse.ArgumentParser(
        description="Прогон синтетических контролей стенда 8.4 без реального портала и данных."
    )
    parser.add_argument("outdir", help="приватный каталог артефактов прогона")
    parser.add_argument(
        "--prepare-only",
        action="store_true",
        help="только собрать входные файлы 0600 и portal dataset, без сети, CLI и БД",
    )
    parser.add_argument(
        "--external-portal",
        action="store_true",
        help="не запускать fake_portal.py, использовать уже слушающий 127.0.0.1:8081",
    )
    args = parser.parse_args()

    os.makedirs(args.outdir, mode=0o700, exist_ok=True)
    os.chmod(args.outdir, 0o700)

    if args.prepare_only:
        errors = check_profile_env()
        if errors:
            for error in errors:
                print(error, file=sys.stderr)
            return 2
        corpus = prepare(args.outdir)
        print("prepared_controls=%d" % len(corpus["families"]))
        return 0

    errors = check_run_env()
    if errors:
        for error in errors:
            print(error, file=sys.stderr)
        return 2
    try:
        prepare(args.outdir)
        return run_controls(args.outdir, external_portal=args.external_portal)
    except RuntimeError as exc:
        print(str(exc), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
