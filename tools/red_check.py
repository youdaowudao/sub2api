#!/usr/bin/env python3
"""RED 回归核对：在同一次 CI 里证明新测试在旧代码上失败、在新代码上通过。

规则（写在提交说明里，一行一条；本批各提交的 RED 行累加）：
  RED: <包路径> <测试名> [<测试名> ...]   例：RED: ./internal/handler TestFoo TestBar/case_a
  RED: 无 <理由>                           该修复不适合 RED 时写明理由，由代码 Review 核对
  RED: 撤回 <包路径> <测试名> [...]        撤回之前写错的 RED 目标（不能改写历史，只能追加撤回）
  RED-TEST-SOURCE: <合并第一父提交>       限定旧包测试集合；续批及独立支线保留各自合法来源，汇合后按两父历史合并路径。
  - 包路径必须是单个包，如 ./internal/handler，不接受 ./... 这类多包写法。
  - 每个改动 backend Go 代码的“修复:”或“fix:”提交，本身或之后的提交里必须有仍然有效的 RED 目标或豁免。
  - 格式写错的 RED 行只警告、不计入，在新提交里写正确的行即可；撤回后可以重新声明。
  - 测试被跳过不算通过，也不改用集成测试；只有单元测试里找不到该测试时才改用集成测试。

判定：
  - 旧代码 = 本分支与 origin/main 的分叉点，只把目标包目录下本批改动的 _test.go 和该包 testdata/ 换成新版本；
    旧侧额外使用 red_old 构建标签，让只依赖新功能、不是 RED 回归目标的测试文件可用 !red_old 排除；普通测试与新侧仍按原标签运行。
    指定测试必须实际执行且自身报告失败。编译失败、未执行、跳过、只有包级失败都不算 RED。
  - 新代码 = 当前提交；指定测试必须实际执行并通过，且 go test 正常退出。
  - 没有 RED 行且不需要时，输出“不适用”并通过。
"""
from dataclasses import dataclass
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


def run_target(module_dir: pathlib.Path, pkg: str, name: str, tag: str) -> tuple[str, int, str, dict[str, str]]:
    """返回目标结果、退出码、日志尾部与子用例的 JSON 终止事件。"""
    proc = subprocess.run(
        ["go", "test", f"-tags={tag}", "-count=1", "-json", "-run", anchored(name), pkg],
        cwd=module_dir, capture_output=True, text=True,
    )
    result, output, parent_skipped = "not-run", [], False
    child_results: dict[str, str] = {}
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
        subtest = event.get("Test")
        action = event.get("Action")
        if isinstance(subtest, str) and subtest.startswith(name + "/") and action in ("pass", "fail", "skip"):
            child_results[subtest] = action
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
    # Keep only names and terminal status as evidence for child tests; never
    # emit success-case raw test output or run the package a second time.
    return result, proc.returncode, "\n".join(text.splitlines()[-25:]), child_results


def changed_go(sha: str) -> bool:
    # 合并提交按第一父提交比较。
    files = git_z("diff", "--name-only", "--no-renames", "-z", f"{sha}^1", sha)
    return any(f.startswith(f"{MODULE}/") and f.endswith(".go") for f in files)


def is_ancestor(ancestor: str, descendant: str) -> bool:
    proc = subprocess.run(["git", "merge-base", "--is-ancestor", ancestor, descendant], capture_output=True)
    if proc.returncode not in (0, 1):
        raise ValueError("无法核对 RED 测试快照的祖先关系")
    return proc.returncode == 0


@dataclass
class RedHistory:
    commits: list[str]
    targets: dict[tuple[str, str], int]
    waivers: list[int]
    markers: list[tuple[str, str]]
    positive_packages: dict[str, set[int]]


def read_history(base: str, head: str, verbose: bool = False) -> RedHistory:
    commits = git("rev-list", "--topo-order", f"{base}..{head}").split()
    report = print if verbose else lambda *_: None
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
                    report(f"::warning::{sha[:9]} 的 'RED: 无' 没有写理由，不计入")
                    continue
                waivers.append(i)
                report(f"RED 豁免（{sha[:9]}）：{' '.join(parts[1:])}")
                continue
            withdraw = parts[:1] == ["撤回"]
            if withdraw:
                parts = parts[1:]
            if len(parts) < 2 or not PKG.match(parts[0]):
                report(f"::warning::{sha[:9]} 的 RED 行格式错误，不计入：{entry!r}（应为 'RED: ./<单个包> <测试名>...'）")
                continue
            for name in parts[1:]:
                key = (parts[0], name)
                if withdraw:
                    if targets.pop(key, None) is None:
                        report(f"::warning::{sha[:9]} 撤回的 {key[0]} {key[1]} 当前没有生效的声明")
                    else:
                        report(f"撤回（{sha[:9]}）：{key[0]} {key[1]}")
                else:
                    targets[key] = i
                    positive_packages.setdefault(key[0], set()).add(i)

    return RedHistory(commits, targets, waivers, test_sources, positive_packages)


def validate_snapshot(base: str, head: str, history: RedHistory) -> tuple[str, str] | None:
    if not history.markers:
        return None
    if len(history.markers) != 1:
        raise ValueError("本批只能有一条 RED-TEST-SOURCE 声明")
    marker, source = history.markers[0]
    if not re.fullmatch(r"[0-9a-fA-F]{40}", source):
        raise ValueError("RED-TEST-SOURCE 必须是完整的 40 位提交 ID")
    source = source.lower()
    parents = git("rev-list", "--parents", "-n", "1", marker).split()
    if len(parents) != 3 or parents[1] != source:
        raise ValueError("RED-TEST-SOURCE 必须声明在双亲合并提交中，并指向其第一父提交")
    if not is_ancestor(base, source) or not is_ancestor(source, marker) or not is_ancestor(marker, head):
        raise ValueError("RED 测试快照必须位于旧基线与当前合并历史之间")
    for index in set(history.targets.values()):
        commit = history.commits[index]
        if is_ancestor(commit, source):
            continue
        if commit == marker or not is_ancestor(marker, commit):
            raise ValueError("RED 目标不在选定快照或其合并后的续批历史中")
    return marker, source


def selected_test_changes(base: str, head: str, packages: set[str]) -> tuple[list[str], list[str]]:
    raw = git_z("diff", "--name-status", "--no-renames", "-z", base, head)
    changed = [(raw[i], raw[i + 1]) for i in range(0, len(raw) - 1, 2)]
    removed, restored = set(), set()
    for pkg in sorted(packages):
        pkg_prefix = f"{MODULE}/{pkg[2:].rstrip('/')}/"
        for status, path in changed:
            rel = path[len(pkg_prefix):] if path.startswith(pkg_prefix) else None
            if rel is None or not ((rel.endswith("_test.go") and "/" not in rel) or rel == "testdata" or rel.startswith("testdata/")):
                continue
            (removed if status == "D" else restored).add(path)
    return sorted(removed), sorted(restored)


def require_same_test_paths(source: str, head: str, paths: set[str]) -> None:
    if source != head and paths:
        proc = subprocess.run(["git", "--literal-pathspecs", "diff", "--quiet", source, head, "--", *sorted(paths)])
        if proc.returncode != 0:
            raise ValueError("RED 快照中的选中测试/fixture 已被修改，必须与 HEAD 逐文件一致")


@dataclass
class PackageSelection:
    paths: set[str]
    ranges: set[tuple[str, str]]


def select_range(start: str, end: str, pkg: str) -> PackageSelection:
    removed, restored = selected_test_changes(start, end, {pkg})
    return PackageSelection(set(removed + restored), {(start, end)})


def check_scope_overlap(selections: dict[str, PackageSelection]) -> None:
    for pkg, selection in selections.items():
        for other, other_selection in selections.items():
            if selection.ranges != other_selection.ranges and (other == pkg + "/testdata" or other.startswith(pkg + "/testdata/")):
                raise ValueError(f"不同 RED 测试来源的包覆盖相同 fixture 范围: {pkg} 与 {other}")


def parallel_join(base: str, head: str, marker: str) -> tuple[str, str, str] | None:
    # The snapshot merge itself excludes a parent; a later true join has
    # both parents containing that marker and independent histories.
    # Follow actual ancestry even when HEAD is an ordinary follow-up commit.
    for merge in git("rev-list", "--first-parent", "--merges", f"{base}..{head}").split():
        parents = git("rev-list", "--parents", "-n", "1", merge).split()[1:]
        if len(parents) != 2:
            if merge != marker and sum(is_ancestor(marker, parent) for parent in parents) > 1:
                raise ValueError("RED 并行汇合必须为双亲合并")
            continue
        left, right = parents
        if is_ancestor(marker, left) and is_ancestor(marker, right) and not is_ancestor(left, right) and not is_ancestor(right, left):
            return merge, left, right
    return None


def file_state(commit: str, path: str) -> str | None:
    # Compare exact leaf entries, including mode and blob; a directory at
    # the same name is absence of the old file, not an additional fixture.
    for entry in git_z("--literal-pathspecs", "ls-tree", "--full-tree", "-z", commit, "--", path):
        meta, name = entry.split("\t", 1)
        if name == path and meta.split()[1] != "tree":
            return meta
    return None


# Approved relay Q6 format and P public-specification message changes in one
# previously selected test file. Both RED sides still execute HEAD's test.
Q6_JOIN = "2a60a286a10eff72c09d2ef011555e3af79d6426"
Q6_FROZEN = "52fdb60c5130ae33ad115aba70c7493945957ad6"
Q6_PATH = "backend/internal/handler/video_relay_handler_test.go"
Q6_OLD = "100644 blob 6eb728dc2d2744a8f3054b4827081934fd73b57a"
Q6_NEW = "100644 blob b9011bcf07da909081f5825328265cdf0de3bcd2"
# T changes only the approved success cases in that same selected file. Keep
# the inner Q6 join's exact endpoint; the outer real join has its own endpoint.
T_JOIN = "737d8ac407250b7f11f1e8cdf8fcc08e85650fb9"
T_FROZEN = "5e1204e1553902460b4e52e8d377384f42417db9"
T_NEW = "100644 blob 86716ff27de270434fd212d61b62d8cc2ed53556"


def require_same_joined_test_paths(merge: str, head: str, paths: set[str]) -> None:
    remaining = paths
    if (Q6_PATH in paths and merge == Q6_JOIN and is_ancestor(Q6_FROZEN, head)
            and file_state(merge, Q6_PATH) == Q6_OLD and file_state(head, Q6_PATH) == Q6_NEW):
        remaining = paths - {Q6_PATH}
    elif (Q6_PATH in paths and merge == T_JOIN and is_ancestor(T_JOIN, T_FROZEN)
            and is_ancestor(T_FROZEN, head) and file_state(merge, Q6_PATH) == Q6_NEW
            and file_state(T_FROZEN, Q6_PATH) == Q6_NEW and file_state(head, Q6_PATH) == T_NEW):
        remaining = paths - {Q6_PATH}
    require_same_test_paths(merge, head, remaining)


# The video coexistence branch and the independently reviewed scoped-operations
# branch meet at this exact pair of parents. The former protects explicitly
# mixed accounts; the latter replaces the old unsupported advanced video
# contract with the approved advanced read/write contract. Their combined test
# preserves both assertions. Both branches also moved the identical baseline
# helpers into separate files; retain exactly one copy. As with Q6/T above,
# this is restricted to the approved Git objects, not a relaxed join rule.
VIDEO_SPEECH_JOIN_PARENTS = (
    "9fb6251b68b82a5edc9bbd73d7ea3c960f3b37ab",
    "a66ee3007629726e93b59c262f633347428c5719",
    "2b75a3a0935526848b8f06e471b2570a8cbd995a",
)
VIDEO_SPEECH_SCOPED_PATH = "backend/internal/repository/custom_admin_key_video_contract_integration_test.go"
VIDEO_SPEECH_SCOPED_STATES = (
    "100644 blob ec7d53f18aa9f853a83b53c296804ab044c5d572",
    "100644 blob 9006656ef49eb79e4a0dd8ea986dfee96f4fe619",
    "100644 blob cd0b3c2f29e18be53d3bf42fd1f9ed67fc6159ba",
    "100644 blob 752000639d75d5e6ef838214f9538b2686b1c9c6",
)
VIDEO_SPEECH_DUPLICATE_PATH = "backend/internal/service/video_relay_shared_fixtures_test.go"
VIDEO_SPEECH_DUPLICATE_STATE = "100644 blob f902a9a9d31876e5c88f11fe69e1e1bcd0dcc725"
VIDEO_SPEECH_RETAINED_PATH = "backend/internal/service/video_relay_shared_test_helpers_test.go"
VIDEO_SPEECH_RETAINED_STATE = "100644 blob 05dabca450138b782fdb4bea6979d168bbf37e44"


def approved_video_speech_join_path(common: str, left: str, right: str, merge: str, path: str,
                                    states: tuple[str | None, ...], left_paths: set[str], right_paths: set[str]) -> bool:
    if ((common, left, right) != VIDEO_SPEECH_JOIN_PARENTS or path in left_paths or path not in right_paths):
        return False
    if path == VIDEO_SPEECH_SCOPED_PATH:
        return states == VIDEO_SPEECH_SCOPED_STATES
    if path == VIDEO_SPEECH_DUPLICATE_PATH:
        return (states == (None, None, VIDEO_SPEECH_DUPLICATE_STATE, None)
                and VIDEO_SPEECH_RETAINED_PATH in left_paths
                and file_state(left, VIDEO_SPEECH_RETAINED_PATH) == VIDEO_SPEECH_RETAINED_STATE
                and file_state(merge, VIDEO_SPEECH_RETAINED_PATH) == VIDEO_SPEECH_RETAINED_STATE)
    return False


def verify_join_paths(common: str, left: str, right: str, merge: str,
                      left_paths: set[str], right_paths: set[str]) -> None:
    for path in sorted(left_paths | right_paths):
        states = tuple(file_state(commit, path) for commit in (common, left, right, merge))
        original, a, b, actual = states
        if ((common, left, right) == VIDEO_SPEECH_JOIN_PARENTS
                and path in (VIDEO_SPEECH_SCOPED_PATH, VIDEO_SPEECH_DUPLICATE_PATH)):
            if not approved_video_speech_join_path(common, left, right, merge, path, states, left_paths, right_paths):
                raise ValueError(f"RED 视频与语音汇合不符合已核对的测试来源: {path}")
            continue
        if (a != original and path not in left_paths) or (b != original and path not in right_paths):
            raise ValueError(f"RED 汇合包含未归属的同路径变更: {path}")
        if a == b:
            expected = a
        elif a == original:
            expected = b
        elif b == original:
            expected = a
        else:
            raise ValueError(f"RED 汇合两父对同路径有不同变更: {path}")
        if actual != expected:
            raise ValueError(f"RED 汇合修改了两父已选中的测试/fixture: {path}")


def merge_selection(left: PackageSelection, right: PackageSelection) -> PackageSelection:
    return PackageSelection(left.paths | right.paths, left.ranges | right.ranges)


def report_sources(head: str, selections: dict[str, PackageSelection]) -> None:
    for pkg, selection in sorted(selections.items()):
        spans = ", ".join(f"{start}..{end}" for start, end in sorted(selection.ranges))
        print(f"旧侧测试来源: {pkg}（{head}） {spans}")


def select_history_paths(base: str, head: str, history: RedHistory, verbose: bool = False) -> dict[str, PackageSelection]:
    snapshot = validate_snapshot(base, head, history)
    packages = {pkg for pkg, _ in history.targets}
    if snapshot is None:
        return {pkg: select_range(base, head, pkg) for pkg in packages}
    marker, source = snapshot
    declared = {pkg: {history.commits[index] for (p, _), index in history.targets.items() if p == pkg}
                for pkg in packages}
    join = parallel_join(base, head, marker)
    result = {}
    if join is not None:
        merge, left, right = join
        commons = git("merge-base", "--all", left, right).split()
        if len(commons) != 1 or not is_ancestor(marker, commons[0]):
            raise ValueError("RED 汇合无法确定唯一共同祖先")
        left_selection = select_history_paths(base, left, read_history(base, left), verbose)
        right_selection = select_history_paths(base, right, read_history(base, right), verbose)
        left_paths = set().union(*(sel.paths for pkg, sel in left_selection.items() if pkg in packages))
        right_paths = set().union(*(sel.paths for pkg, sel in right_selection.items() if pkg in packages))
        verify_join_paths(commons[0], left, right, merge, left_paths, right_paths)
        if verbose:
            print(f"RED 并行汇合: {merge}（共同祖先 {commons[0]}；父 {left} / {right}）")
            report_sources(left, left_selection)
            report_sources(right, right_selection)
        for pkg in packages:
            for commit in declared[pkg]:
                if is_ancestor(commit, left) or is_ancestor(commit, right):
                    continue
                if commit == merge or not is_ancestor(merge, commit):
                    raise ValueError(f"RED 目标不在两父或汇合后的续批历史中: {pkg}")
            parents = [selection[pkg] for selection in (left_selection, right_selection) if pkg in selection]
            if parents:
                picked = parents[0]
                if len(parents) == 2:
                    picked = merge_selection(*parents)
            else:
                # A newly declared package can still use the original
                # snapshot, but not unselected files brought by either parent.
                picked = select_range(base, source, pkg)
                require_same_test_paths(source, merge, picked.paths)
            if any(commit != merge and is_ancestor(merge, commit) for commit in declared[pkg]):
                later = select_range(merge, head, pkg)
                require_same_test_paths(merge, head, picked.paths - later.paths)
                picked = merge_selection(picked, later)
            else:
                require_same_joined_test_paths(merge, head, picked.paths)
            result[pkg] = picked
    elif marker in git("rev-list", "--first-parent", f"{base}..{head}").split():
        # First-parent continuation of the snapshot: preserve source paths;
        # only a package with a later effective declaration can add post-marker deltas.
        for pkg in packages:
            picked = select_range(base, source, pkg)
            require_same_test_paths(source, marker, picked.paths)
            if any(commit != marker and is_ancestor(marker, commit) for commit in declared[pkg]):
                later = select_range(marker, head, pkg)
                require_same_test_paths(source, head, picked.paths - later.paths)
                picked = merge_selection(picked, later)
            else:
                require_same_test_paths(source, head, picked.paths)
            result[pkg] = picked
    else:
        # Independent branch that integrated the snapshot through its other
        # parent: old declared packages remain locked, newly declared
        # independent packages use their full branch test history.
        frozen = {pkg for pkg, indices in history.positive_packages.items()
                  if any(is_ancestor(history.commits[i], source) for i in indices)}
        for pkg in packages:
            if pkg in frozen:
                if any(not is_ancestor(commit, source) for commit in declared[pkg]):
                    raise ValueError(f"{pkg} 已锁定 RED 快照，不能遗漏续批回归")
                picked = select_range(base, source, pkg)
                require_same_test_paths(source, head, picked.paths)
            else:
                picked = select_range(base, head, pkg)
            result[pkg] = picked
    check_scope_overlap(result)
    return result


def collect_test_changes(base: str, head: str, selections: dict[str, PackageSelection]) -> tuple[list[str], list[str]]:
    chosen = set().union(*(selection.paths for selection in selections.values()))
    removed, restored = selected_test_changes(base, head, set(selections))
    return [p for p in removed if p in chosen], [p for p in restored if p in chosen]


def main() -> int:
    base = git("merge-base", "origin/main", "HEAD").strip()
    head = git("rev-parse", "HEAD").strip()
    print(f"基线（分叉点）: {base}\n当前提交: {head}")
    history = read_history(base, head, verbose=True)
    commits, targets, waivers = history.commits, history.targets, history.waivers
    try:
        selections = select_history_paths(base, head, history, verbose=True)
        removed, restored = collect_test_changes(base, head, selections)
    except (ValueError, subprocess.CalledProcessError) as exc:
        print(f"::error::{exc}")
        return 1
    report_sources(head, selections)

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
                new_result, new_code, new_tail, new_children = run_target(root / MODULE, pkg, name, tag)
                if new_result != "not-run":
                    break
            old_result, old_code, old_tail, old_children = run_target(old_dir / MODULE, pkg, name, f"{tag},red_old")
            red_ok = old_result == "fail"
            green_ok = new_result == "pass" and new_code == 0
            print(f"{'通过' if red_ok and green_ok else '不通过'}  {pkg} {name}（-tags={tag}）：旧代码={old_result}，旧代码退出码={old_code}，新代码={new_result}，新代码退出码={new_code}")
            for side, children in (("旧侧", old_children), ("新侧", new_children)):
                for child, status in sorted(children.items()):
                    print(f"{side} [RED 子用例] {json.dumps(child, ensure_ascii=False)}={status}")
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
