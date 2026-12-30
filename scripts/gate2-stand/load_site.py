#!/usr/bin/env python3
"""Загрузка синтетических SITE-записей стенда 8.4 в public.children.

Использует psql и окружение: SITE_DSN либо SITE_HOST/SITE_PORT/SITE_NAME/
SITE_USER/SITE_PASSWORD. Birthday записывается как timestamp без зоны в
00:00:00 целевой даты (UTC), что после преобразования UTC -> Europe/Moscow
(+03:00) даёт ту же календарную дату; после вставки скрипт проверяет это
SQL-запросом. Наружу печатаются только количества.
"""
import argparse
import os
import shutil
import subprocess
import sys
import urllib.parse

import corpus as corpus_mod


def _sql_literal(value):
    return "'" + str(value).replace("'", "''") + "'"


def build_sql(corpus, recreate=False):
    sites = [family["site"] for family in corpus["families"]]
    lines = ["BEGIN;"]
    if recreate:
        lines.append("DROP TABLE IF EXISTS public.children;")
    lines.append(
        "CREATE TABLE IF NOT EXISTS public.children ("
        "id BIGINT PRIMARY KEY, title VARCHAR NULL, birthday TIMESTAMP NULL);"
    )
    values = []
    for site in sites:
        timestamp = site["birthday"] + " 00:00:00"
        values.append("(%d,%s,TIMESTAMP %s)" % (
            int(site["id"]),
            _sql_literal(site["title"]),
            _sql_literal(timestamp),
        ))
    lines.append(
        "INSERT INTO public.children (id,title,birthday) VALUES "
        + ",".join(values)
        + " ON CONFLICT (id) DO UPDATE SET title=EXCLUDED.title, birthday=EXCLUDED.birthday;"
    )
    expected = []
    for site in sites:
        expected.append("(%d,DATE %s)" % (
            int(site["id"]),
            _sql_literal(site["birthday"]),
        ))
    lines.append(
        "WITH expected(id, day) AS (VALUES " + ",".join(expected) + ") "
        "SELECT count(*) FROM public.children c JOIN expected e ON e.id=c.id "
        "WHERE ((c.birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date = e.day;"
    )
    lines.append("COMMIT;")
    return "\n".join(lines) + "\n"


def _reject_unsafe_target(host, port):
    # Стенд пишет только во временную локальную PG; защита от случайного
    # указания реальной SITE-БД (review finding M1).
    if host != "127.0.0.1" or str(port) != "6432":
        raise RuntimeError(
            "stand load_site.py only accepts 127.0.0.1:6432, got %s:%s" % (host, port)
        )


def _psql_command():
    dsn = os.environ.get("SITE_DSN")
    base = ["psql", "-X", "-q", "-At", "-v", "ON_ERROR_STOP=1"]
    env = os.environ.copy()
    env["PGCONNECT_TIMEOUT"] = env.get("PGCONNECT_TIMEOUT", "5")
    env["PGSSLMODE"] = env.get("PGSSLMODE", "disable")
    if dsn:
        parsed = urllib.parse.urlparse(dsn)
        _reject_unsafe_target(parsed.hostname or "", parsed.port or 5432)
        if os.environ.get("SITE_PASSWORD"):
            env["PGPASSWORD"] = os.environ["SITE_PASSWORD"]
        return base + [dsn], env
    required = ("SITE_HOST", "SITE_PORT", "SITE_NAME", "SITE_USER", "SITE_PASSWORD")
    missing = [name for name in required if not os.environ.get(name)]
    if missing:
        raise RuntimeError("missing environment: " + ", ".join(missing))
    _reject_unsafe_target(os.environ["SITE_HOST"], os.environ["SITE_PORT"])
    env["PGPASSWORD"] = os.environ["SITE_PASSWORD"]
    command = base + [
        "-h", os.environ["SITE_HOST"],
        "-p", os.environ["SITE_PORT"],
        "-U", os.environ["SITE_USER"],
        "-d", os.environ["SITE_NAME"],
    ]
    return command, env


def main():
    parser = argparse.ArgumentParser(
        description="Загрузить синтетические SITE-записи в public.children через psql."
    )
    parser.add_argument("--dry-run", action="store_true", help="только проверить построение SQL, без psql")
    parser.add_argument("--recreate", action="store_true", help="DROP TABLE public.children перед созданием")
    args = parser.parse_args()

    corpus = corpus_mod.build_corpus()
    sites = corpus["families"]
    sql = build_sql(corpus, recreate=args.recreate)
    if args.dry_run:
        print("sites=%d recreate=%s" % (len(sites), "true" if args.recreate else "false"))
        return 0

    if shutil.which("psql") is None:
        print("psql is not available", file=sys.stderr)
        return 2
    try:
        command, env = _psql_command()
    except RuntimeError as exc:
        print(str(exc), file=sys.stderr)
        return 2
    result = subprocess.run(command, input=sql, text=True, capture_output=True, env=env)
    if result.returncode != 0:
        print("psql exited with code %d" % result.returncode, file=sys.stderr)
        return 1
    output = [line.strip() for line in result.stdout.splitlines() if line.strip()]
    verified = 0
    if output:
        try:
            verified = int(output[-1])
        except ValueError:
            verified = -1
    if verified != len(sites):
        print(
            "birthday UTC->Europe/Moscow verification failed: sites=%d verified=%d"
            % (len(sites), verified),
            file=sys.stderr,
        )
        return 1
    print("sites=%d verified=%d" % (len(sites), verified))
    return 0


if __name__ == "__main__":
    sys.exit(main())
