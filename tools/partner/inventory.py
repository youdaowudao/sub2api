#!/usr/bin/env python3
"""分站归属清单的对照工具。

清单放在同目录：routes.tsv（全部接口）、user_code.tsv（碰用户表的代码和数据库脚本）。
每行末尾两列是人工标的归属和说明，没标的写 ?。接口标“归谁用”，代码标“会查到哪些人”。
接口的归属跟着网址走。外面包了一层的处理函数（例如 routes/account_scope.go）只能看到外层的名字，
网址不变、只换里面的函数时不会提示，这种改动靠 Review。

  inventory.py check  --routes 实际接口 --users 实际代码 [--strict]   对照，默认只提示
  inventory.py update --routes 实际接口 --users 实际代码              把变化写进清单，新的和变过的标成 ?
"""
import argparse
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
COLUMNS, STAMP = 4, 3  # 前四列来自代码；第四列（处理函数或内容指纹）变了就要重新看
# 名称：(清单文件, 用来认同一项的列, 归属能填什么, 表头)
TABLES = {
    "routes": ("routes.tsv", (0, 1, 2), {"主站", "分站", "都能用", "系统", "?"}, "入口\t方法\t路径\t处理函数\t归谁用\t说明"),
    "users": ("user_code.tsv", (1, 2), {"只主站", "只分站", "两边", "系统", "?"}, "种类\t文件\t函数\t指纹\t会查到哪些人\t说明"),
}


def read(path, columns, extra=0):
    rows = []
    for number, line in enumerate(pathlib.Path(path).read_text(encoding="utf-8").splitlines(), 1):
        if not line or line.startswith("#"):
            continue
        parts = line.split("\t")
        if len(parts) != columns + extra:
            raise ValueError(f"{path}:{number} 应有 {columns + extra} 列，实际 {len(parts)} 列")
        rows.append(parts)
    return rows


def index(rows, key):
    """同一个文件里可能有同名的包级声明，按出现顺序区分，不能互相覆盖。"""
    result, seen = {}, {}
    for row in rows:
        base = tuple(row[i] for i in key)
        seen[base] = seen.get(base, 0) + 1
        result[(*base, seen[base])] = row
    return result


def compare(name, actual_path, directory=HERE):
    filename, key, owners, _ = TABLES[name]
    actual = index(read(actual_path, COLUMNS), key)
    path = pathlib.Path(directory) / filename
    listed = index(read(path, COLUMNS, 2), key) if path.exists() else {}
    bad = [row for row in listed.values() if row[COLUMNS] not in owners]
    if bad:
        raise ValueError(f"{filename} 的归属只能填 {'、'.join(sorted(owners))}：{bad[0]}")
    messages = []
    for item in sorted(actual.keys() - listed.keys()):
        messages.append(f"新增，还没标归属：{' '.join(actual[item][:3])}")
    for item in sorted(listed.keys() - actual.keys()):
        messages.append(f"清单里有，代码里没有了：{' '.join(listed[item][:3])}")
    for item in sorted(actual.keys() & listed.keys()):
        if actual[item][STAMP] != listed[item][STAMP]:
            messages.append(f"内容变了，要重新看：{' '.join(actual[item][:3])}")
        elif listed[item][COLUMNS] == "?":
            messages.append(f"还没标归属：{' '.join(actual[item][:3])}")
    return messages, actual, listed


def update(name, actual_path, directory=HERE):
    filename, _, _, header = TABLES[name]
    _, actual, listed = compare(name, actual_path, directory)
    lines = ["# " + header]
    for item, row in sorted(actual.items(), key=lambda pair: pair[1]):
        old = listed.get(item)
        owner, note = (old[COLUMNS], old[COLUMNS + 1]) if old else ("?", "")
        if old and old[STAMP] != row[STAMP]:
            owner = "?"
        lines.append("\t".join([*row, owner, note]))
    (pathlib.Path(directory) / filename).write_text("\n".join(lines) + "\n", encoding="utf-8")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("action", choices=["check", "update"])
    parser.add_argument("--routes")
    parser.add_argument("--users")
    parser.add_argument("--strict", action="store_true", help="有变化或没标完就报错")
    args = parser.parse_args(argv)
    given = [(name, getattr(args, name)) for name in TABLES if getattr(args, name)]
    if not given:
        parser.error("至少给 --routes 或 --users")
    count = 0
    for name, actual in given:
        if args.action == "update":
            update(name, actual)
            continue
        messages, found, _ = compare(name, actual)
        count += len(messages)
        print(f"{TABLES[name][0]}：代码里 {len(found)} 项，要处理 {len(messages)} 项")
        for message in messages:
            print(f"::warning title=分站归属清单::{message}")
    return 1 if args.strict and count else 0


if __name__ == "__main__":
    sys.exit(main())
