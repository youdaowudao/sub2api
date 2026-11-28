#!/usr/bin/env python3
"""RED 回归核对：在同一次 CI 里证明新测试在旧代码上失败、在新代码上通过。

规则（写在提交说明里，一行一条；本批各提交的 RED 行累加）：
  RED: <包路径> <测试名> [<测试名> ...]   例：RED: ./internal/handler TestFoo TestBar/case_a
  RED: 无 <理由>                           该修复不适合 RED 时写明理由，由代码 Review 核对
  RED: 撤回 <包路径> <测试名> [...]        撤回之前写错的 RED 目标（不能改写历史，只能追加撤回）
  RED-TEST-SOURCE: <合并第一父提交>       经授权同步上游时限定旧包的测试集合；合并后声明的独立包用 HEAD。
  - 包路径必须是单个包，如 ./internal/handler，不接受 ./... 这类多包写法。
  - 每个改动 backend Go 代码的“修复:”或“fix:”提交，本身或之后的提交里必须有仍然有效的 RED 目标或豁免。
  - 格式写错的 RED 行只警告、不计入，在新提交里写正确的行即可；撤回后可以重新声明。
  - 测试被跳过不算通过，也不改用集成测试；只有单元测试里找不到该测试时才改用集成测试。

判定：
  - 旧代码 = 本分支与 origin/main 的分叉点，只把目标包目录下本批改动的 _test.go 和该包 testdata/ 换成新版本；
    指定测试必须实际执行且自身报告失败。编译失败、未执行、跳过、只有包级失败都不算 RED。
  - 新代码 = 当前提交；指定测试必须实际执行并通过，且 go test 正常退出。
  - 没有 RED 行且不需要时，输出“不适用”并通过。
"""
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile

MODULE = "backend"
TAGS = ("unit", "integration")
NO_FILES = re.compile(r"build constraints exclude all Go files in (.+?)\s*$", re.MULTILINE)
PKG = re.compile(r"^\./[A-Za-z0-9_\-]+(/[A-Za-z0-9_\-]+)*$")


def git(*args: str) -> str:
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout


def git_z(*args: str) -> list[str]:
    # -z 输出按字节读取再拆分，避免文本模式改写路径里的回车等字符。
    out = subprocess.run(["git", *args], check=True, capture_output=True).stdout
    return [p.decode("utf-8", "surrogateescape") for p in out.split(b"\0") if p]


def anchored(name: str) -> str:
    # 每一级子测试分别锚定并转义，避免前缀相同的其他测试被一起选中。
    return "/".join(f"^{re.escape(part)}$" for part in name.split("/"))


def red_lines(message: str) -> list[str]:
    return [line[4:].strip() for line in message.splitlines() if line.startswith("RED:")]


def run_target(module_dir: pathlib.Path, pkg: str, name: str, tag: str) -> tuple[str, int, str]:
    """返回 (目标测试结果, 进程退出码, 日志尾部)。结果为 pass / fail / skipped / not-run / build-failed。"""
    proc = subprocess.run(
        ["go", "test", f"-tags={tag}", "-count=1", "-json", "-run", anchored(name), pkg],
        cwd=module_dir, capture_output=True, text=True,
    )
    result, output, parent_skipped = "not-run", [], False
    parts = name.split("/")
    ancestors = {"/".join(parts[:k]) for k in range(1, len(parts))}
    for line in proc.stdout.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            output.append(line)
            continue
        if event.get("Output"):
            output.append(event["Output"].rstrip("\n"))
        if event.get("Test") == name and event.get("Action") in ("pass", "fail", "skip"):
            result = {"pass": "pass", "fail": "fail", "skip": "skipped"}[event["Action"]]
        if event.get("Test") in ancestors and event.get("Action") == "skip":
            parent_skipped = True
    if result == "not-run" and parent_skipped:
        result = "skipped"  # 父测试跳过导致子测试没有运行，按跳过处理，不改用集成测试
    text = "\n".join(output + proc.stderr.splitlines())
    # 只有目标包自身因构建标签没有可编译文件时才算“找不到”，依赖包编译失败仍算编译失败。
    target_dir = (module_dir / pkg[2:]).resolve()
    own_no_files = any(pathlib.Path(m).resolve() == target_dir for m in NO_FILES.findall(text))
    if result == "not-run" and proc.returncode != 0 and not own_no_files:
        result = "build-failed"
    return result, proc.returncode, "\n".join(text.splitlines()[-25:])


def changed_go(sha: str) -> bool:
    # 合并提交按第一父提交比较。
    files = git_z("diff", "--name-only", "--no-renames", "-z", f"{sha}^1", sha)
    return any(f.startswith(f"{MODULE}/") and f.endswith(".go") for f in files)


def is_ancestor(ancestor: str, descendant: str) -> bool:
    proc = subprocess.run(["git", "merge-base", "--is-ancestor", ancestor, descendant], capture_output=True)
    if proc.returncode not in (0, 1):
        raise ValueError("无法核对 RED 测试快照的祖先关系")
    return proc.returncode == 0


def resolve_test_sources(base: str, head: str, commits: list[str], targets: dict,
                         declarations: list[tuple[str, str]], positive_packages: dict[str, set[int]]) -> dict[str, str]:
    packages = {pkg for pkg, _ in targets}
    if not declarations:
        return dict.fromkeys(packages, head)
    if len(declarations) != 1:
        raise ValueError("本批只能有一条 RED-TEST-SOURCE 声明")
    declaring_commit, source = declarations[0]
    if not re.fullmatch(r"[0-9a-fA-F]{40}", source):
        raise ValueError("RED-TEST-SOURCE 必须是完整的 40 位提交 ID")
    source = source.lower()
    parents = git("rev-list", "--parents", "-n", "1", declaring_commit).split()
    if len(parents) != 3 or parents[1] != source:
        raise ValueError("RED-TEST-SOURCE 必须声明在双亲合并提交中，并指向其第一父提交")
    if not is_ancestor(base, source) or not is_ancestor(source, declaring_commit) or not is_ancestor(declaring_commit, head):
        raise ValueError("RED 测试快照必须位于旧基线与当前合并历史之间")

    # 曾在快照历史内正向声明过的包固定使用快照，包括后来撤回的声明。
    frozen_packages = {pkg for pkg, indices in positive_packages.items()
                       if any(is_ancestor(commits[i], source) for i in indices)}
    sources = {}
    for (pkg, _), index in targets.items():
        commit = commits[index]
        if pkg in frozen_packages:
            if not is_ancestor(commit, source):
                raise ValueError(f"{pkg} 已锁定 RED 快照，不能使用该快照遗漏后续声明的回归测试")
            sources[pkg] = source
        else:
            if commit == declaring_commit or not is_ancestor(declaring_commit, commit):
                raise ValueError(f"{pkg} 的 RED 声明不在测试快照合并之后的历史中")
            sources[pkg] = head

    # 包根只选直接测试文件；testdata 则递归。不同来源的包若落入
    # 另一包的 fixture 范围，即使当前没有相同变更文件也不能安全混用。
    for pkg, selected in sources.items():
        for other, other_source in sources.items():
            if selected != other_source and (other == pkg + "/testdata" or other.startswith(pkg + "/testdata/")):
                raise ValueError(f"不同 RED 测试来源的包覆盖相同 fixture 范围: {pkg} 与 {other}")
    return sources


def test_changes(base: str, head: str, source: str, packages: set[str]) -> tuple[list[str], list[str]]:
    raw = git_z("diff", "--name-status", "--no-renames", "-z", base, source)
    changed = [(raw[i], raw[i + 1]) for i in range(0, len(raw) - 1, 2)]
    removed, restored = [], []
    for pkg in sorted(packages):
        pkg_prefix = f"{MODULE}/{pkg[2:].rstrip('/')}/"
        for status, path in changed:
            rel = path[len(pkg_prefix):] if path.startswith(pkg_prefix) else None
            if rel is None or not ((rel.endswith("_test.go") and "/" not in rel) or rel == "testdata" or rel.startswith("testdata/")):
                continue
            (removed if status == "D" else restored).append(path)
    if source != head and (removed or restored):
        proc = subprocess.run(["git", "--literal-pathspecs", "diff", "--quiet", source, head, "--", *removed, *restored])
        if proc.returncode != 0:
            raise ValueError("RED 快照中的选中测试/fixture 已被修改，必须与 HEAD 逐文件一致")
    return removed, restored


def collect_test_changes(base: str, head: str, sources: dict[str, str]) -> tuple[list[str], list[str]]:
    by_source: dict[str, set[str]] = {}
    for pkg, source in sources.items():
        by_source.setdefault(source, set()).add(pkg)
    removed, restored = set(), set()
    for source, packages in by_source.items():
        deletes, updates = test_changes(base, head, source, packages)
        removed.update(deletes)
        restored.update(updates)
    return sorted(removed), sorted(restored)


def main() -> int:
    base = git("merge-base", "origin/main", "HEAD").strip()
    head = git("rev-parse", "HEAD").strip()
    commits = git("rev-list", "--topo-order", f"{base}..{head}").split()  # 新到旧，保证子提交在父提交之前
    print(f"基线（分叉点）: {base}\n当前提交: {head}")

    # 按提交从旧到新维护当前有效声明：目标 -> 最近一次声明它的提交序号（序号越小越新），撤回即移除。
    # 格式错误的行只警告、不计入；最后统一核对每个修复提交是否被有效目标或豁免覆盖。
    targets: dict[tuple[str, str], int] = {}
    positive_packages: dict[str, set[int]] = {}
    waivers: list[int] = []
    test_sources: list[tuple[str, str]] = []
    for i in reversed(range(len(commits))):
        sha = commits[i]
        message = git("log", "-1", "--format=%B", sha)
        test_sources.extend((sha, line[len("RED-TEST-SOURCE:"):].strip())
                            for line in message.splitlines() if line.startswith("RED-TEST-SOURCE:"))
        for entry in red_lines(message):
            parts = entry.split()
            if parts[:1] == ["无"]:
                if len(parts) < 2:
                    print(f"::warning::{sha[:9]} 的 'RED: 无' 没有写理由，不计入")
                    continue
                waivers.append(i)
                print(f"RED 豁免（{sha[:9]}）：{' '.join(parts[1:])}")
                continue
            withdraw = parts[:1] == ["撤回"]
            if withdraw:
                parts = parts[1:]
            if len(parts) < 2 or not PKG.match(parts[0]):
                print(f"::warning::{sha[:9]} 的 RED 行格式错误，不计入：{entry!r}（应为 'RED: ./<单个包> <测试名>...'）")
                continue
            for name in parts[1:]:
                key = (parts[0], name)
                if withdraw:
                    if targets.pop(key, None) is None:
                        print(f"::warning::{sha[:9]} 撤回的 {key[0]} {key[1]} 当前没有生效的声明")
                    else:
                        print(f"撤回（{sha[:9]}）：{key[0]} {key[1]}")
                else:
                    targets[key] = i
                    positive_packages.setdefault(key[0], set()).add(i)

    try:
        sources = resolve_test_sources(base, head, commits, targets, test_sources, positive_packages)
        removed, restored = collect_test_changes(base, head, sources)
    except (ValueError, subprocess.CalledProcessError) as exc:
        print(f"::error::{exc}")
        return 1
    for pkg, source in sorted(sources.items()):
        print(f"旧侧测试来源: {pkg} {source}" + ("（HEAD）" if source == head else "（快照选中文件已逐一核对与 HEAD 一致，旧生产基线不变）"))

    # 每个改动 Go 代码的修复提交，本身或之后（更新）的提交里必须有仍然有效的 RED 目标或豁免。
    for i, sha in enumerate(commits):
        subject = git("log", "-1", "--format=%s", sha).strip()
        if not (subject.startswith(("修复:", "fix:")) and changed_go(sha)):
            continue
        if not any(j <= i for j in list(targets.values()) + waivers):
            print(f"::error::修复提交 {sha[:9]} “{subject}” 及之后的提交里没有有效的 RED 目标或豁免。")
            print("请在新提交说明里写 'RED: ./<包> <测试名>'，或 'RED: 无 <理由>'。")
            return 1

    if not targets:
        print("不适用：本批没有需要核对的 RED 测试。")
        return 0

    root = pathlib.Path(git("rev-parse", "--show-toplevel").strip())
    old_dir = pathlib.Path(tempfile.mkdtemp(prefix="red-old-"))
    failures = []
    try:
        git("worktree", "add", "--detach", str(old_dir), base)
        # 用 git 自己删除和恢复，文件类型、权限、符号链接、目录与文件互换都与新版本一致
        # --literal-pathspecs：路径按字面处理，避免 [ ] * 之类字符被当成通配符
        if removed:
            git("--literal-pathspecs", "-C", str(old_dir), "rm", "-q", "-f", "--", *removed)
        # 删除的路径在换入前核对已不存在（换入后同名处可能是新版本的目录或链接）
        leftover = [p for p in removed if os.path.lexists(old_dir / p)]
        if restored:
            git("--literal-pathspecs", "-C", str(old_dir), "checkout", head, "--", *restored)
        # 自检：旧代码一侧这些路径必须与新版本完全一致（含文件类型和权限），否则 RED 结论不可信
        if removed or restored:
            # 只核对实际换入的文件；删除的路径只核对旧代码一侧已不存在（新版本同名处可能是目录，不展开核对）
            check = subprocess.run(["git", "--literal-pathspecs", "-C", str(old_dir), "diff", "--quiet", head, "--", *restored]) if restored else None
            if (check is not None and check.returncode != 0) or leftover:
                print("::error::旧代码一侧换入的测试文件与新版本不一致，无法给出 RED 结论")
                return 1
        for path in removed:
            print(f"旧代码一侧去掉本批删除的测试文件：{path}")
        for path in restored:
            print(f"旧代码一侧换入新测试文件：{path}")

        for pkg, name in targets:
            for tag in TAGS:
                new_result, new_code, new_tail = run_target(root / MODULE, pkg, name, tag)
                if new_result != "not-run":
                    break
            old_result, old_code, old_tail = run_target(old_dir / MODULE, pkg, name, tag)
            red_ok = old_result == "fail"
            green_ok = new_result == "pass" and new_code == 0
            print(f"{'通过' if red_ok and green_ok else '不通过'}  {pkg} {name}（-tags={tag}）：旧代码={old_result}，旧代码退出码={old_code}，新代码={new_result}，新代码退出码={new_code}")
            if not red_ok:
                reason = {"pass": "新测试在旧代码上也通过，没有证明能抓到这个 bug",
                          "skipped": "旧代码上该测试被跳过，不能算 RED",
                          "not-run": "旧代码上没有执行到该测试（名称写错）",
                          "build-failed": "旧代码上编译失败（测试依赖了本批新增的业务代码），不能算 RED"}[old_result]
                failures.append(f"{pkg} {name}：{reason}\n{old_tail}")
            if not green_ok:
                failures.append(f"{pkg} {name}：新代码上结果为 {new_result}、退出码 {new_code}，应为通过且退出码 0\n{new_tail}")
    finally:
        subprocess.run(["git", "worktree", "remove", "--force", str(old_dir)], capture_output=True)
        shutil.rmtree(old_dir, ignore_errors=True)

    for f in failures:
        print(f"::error::{f.splitlines()[0]}")
        print(f)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
