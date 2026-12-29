#!/usr/bin/env python3
"""Автоподбор выборки 15 фамилий (5 классов x 3) и 30 записей SITE.

Вход:
  cards.jsonl — выгрузка export_entity.py (id, title, birthday)
  site.csv    — CSV из psql: id,title,birthday (дата в Europe/Moscow, YYYY-MM-DD)
Выход:
  aliases.json — пары псевдоним -> {site_id, surname, day}   (приватно, 0600)
  classes.json — псевдоним -> класс                          (приватно, без фамилий)

Если класс не наполняется из-за данных (например, дефисных фамилий меньше трёх),
выборка добирается до целевого объёма из оставшихся кандидатов, а отклонение
фиксируется в warnings. Печатает только агрегаты; фамилии, ID и даты не выводятся.
Классы взаимоисключающие по приоритету: hyphen, yo, short, frequent, rare.
"""
import argparse
import csv
import json
import sys
import unicodedata
from collections import defaultdict

NEED_SURNAMES_PER_CLASS = 3
NEED_RECORDS_PER_CLASS = 6
CLASS_ORDER = ("hyphen", "yo", "short", "frequent", "rare")


def norm(value):
    return unicodedata.normalize("NFC", (value or "").lower()).replace("ё", "е")


def words(title):
    return [w for w in (title or "").split() if w]


def load_cards(path):
    titles = []
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            titles.append(norm(json.loads(line).get("title")))
    return titles


def load_site(path):
    rows = []
    with open(path, encoding="utf-8", newline="") as fh:
        for record in csv.reader(fh):
            if len(record) < 3:
                continue
            site_id, title, day = record[0].strip(), record[1], record[2].strip()
            parts = words(title)
            if len(parts) != 2 or not site_id.isdigit() or site_id.startswith("0"):
                continue
            if len(day) != 10 or day[4] != "-" or day[7] != "-":
                continue
            rows.append((site_id, parts[1], day))
    return rows


def classify(surnames, counts, frequent_min, rare_max):
    classes = defaultdict(list)
    for surname in surnames:
        low = surname.lower()
        if "-" in surname:
            classes["hyphen"].append(surname)
        elif "ё" in low:
            classes["yo"].append(surname)
        elif 2 <= len(surname) <= 4:
            classes["short"].append(surname)
        elif counts[surname] >= frequent_min:
            classes["frequent"].append(surname)
        elif 1 <= counts[surname] <= rare_max:
            classes["rare"].append(surname)
    return classes


def pick_records(records, limit=2):
    """Берёт до limit записей, по возможности с разными датами."""
    chosen = []
    for site_id, day in sorted(records, key=lambda r: r[1]):
        if all(day != d for _, d in chosen):
            chosen.append((site_id, day))
        if len(chosen) == limit:
            return chosen
    for site_id, day in sorted(records, key=lambda r: r[1]):
        if all(site_id != s for s, _ in chosen):
            chosen.append((site_id, day))
        if len(chosen) == limit:
            break
    return chosen


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("cards")
    parser.add_argument("site_csv")
    parser.add_argument("aliases_out")
    parser.add_argument("classes_out")
    parser.add_argument("--frequent-min", type=int, default=100)
    parser.add_argument("--rare-max", type=int, default=3)
    parser.add_argument("--target", type=int, default=30)
    args = parser.parse_args()

    cards = load_cards(args.cards)
    rows = load_site(args.site_csv)
    if not cards or not rows:
        print(json.dumps({"error": "empty input", "cards": len(cards), "site_rows": len(rows)}))
        return 1

    by_surname = defaultdict(list)
    for site_id, surname, day in rows:
        by_surname[surname].append((site_id, day))
    counts = {surname: sum(1 for title in cards if norm(surname) in title) for surname in by_surname}
    classes = classify(list(by_surname), counts, args.frequent_min, args.rare_max)

    aliases, class_map = {}, {}
    used_site_ids, used_surnames = set(), set()
    number = 0

    def add_surname(class_name, surname):
        nonlocal number
        chosen = [(s, d) for s, d in pick_records(by_surname[surname]) if s not in used_site_ids]
        for site_id, day in chosen:
            number += 1
            alias = "A%d" % number
            aliases[alias] = {"site_id": site_id, "surname": surname, "day": day}
            class_map[alias] = class_name
            used_site_ids.add(site_id)
        if chosen:
            used_surnames.add(surname)
        return len(chosen)

    for class_name in CLASS_ORDER:
        candidates = sorted(
            classes[class_name],
            key=lambda s: (-len({d for _, d in by_surname[s]}), counts[s], s),
        )
        picked, records = [], 0
        for surname in candidates:
            if len(picked) >= NEED_SURNAMES_PER_CLASS and records >= NEED_RECORDS_PER_CLASS:
                break
            got = add_surname(class_name, surname)
            if got:
                picked.append(surname)
                records += got

    # Добор до целевого объёма, если класс не наполнился из-за данных.
    if number < args.target:
        spare = []
        for class_name in CLASS_ORDER:
            for surname in classes[class_name]:
                if surname not in used_surnames:
                    spare.append((class_name, surname))
        spare.sort(key=lambda item: (-len({d for _, d in by_surname[item[1]]}), counts[item[1]], item[1]))
        for class_name, surname in spare:
            if number >= args.target:
                break
            add_surname(class_name, surname)

    summary = {name: {"surnames": 0, "records": 0} for name in CLASS_ORDER}
    seen = defaultdict(set)
    for alias, meta in aliases.items():
        class_name = class_map[alias]
        summary[class_name]["records"] += 1
        if meta["surname"] not in seen[class_name]:
            seen[class_name].add(meta["surname"])
            summary[class_name]["surnames"] += 1

    warnings = []
    for class_name in CLASS_ORDER:
        got = summary[class_name]
        if got["surnames"] < NEED_SURNAMES_PER_CLASS or got["records"] < NEED_RECORDS_PER_CLASS:
            warnings.append(
                "sample deviation: %s surnames=%d records=%d (agreed %d/%d; data limit)"
                % (class_name, got["surnames"], got["records"],
                   NEED_SURNAMES_PER_CLASS, NEED_RECORDS_PER_CLASS))
    if number != args.target:
        warnings.append("aliases=%d (need %d)" % (number, args.target))

    with open(args.aliases_out, "w", encoding="utf-8") as fh:
        json.dump(aliases, fh, ensure_ascii=False, indent=1)
    with open(args.classes_out, "w", encoding="utf-8") as fh:
        json.dump(class_map, fh, ensure_ascii=False, indent=1)

    print(json.dumps({
        "classes": summary,
        "aliases": number,
        "target": args.target,
        "frequent_min": args.frequent_min,
        "rare_max": args.rare_max,
        "warnings": warnings,
    }, ensure_ascii=False, indent=1))
    return 0 if number == args.target else 1


if __name__ == "__main__":
    sys.exit(main())
