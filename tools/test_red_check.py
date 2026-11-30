"""Exercise RED test-range guards with real Git history, without running Go."""
import contextlib
import io
import json
import os
import pathlib
import subprocess
import tempfile
import unittest
from unittest import mock

import red_check


class RedTestSourceTests(unittest.TestCase):
    def setUp(self):
        root = pathlib.Path(__file__).resolve().parents[1]
        self.project_root = root
        scratch = root / ".local" / "heavy-validation" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(prefix="red-check-test-", dir=scratch)
        self.addCleanup(self.temp.cleanup)
        self.repo = pathlib.Path(self.temp.name)
        previous = pathlib.Path.cwd()
        os.chdir(self.repo)
        self.addCleanup(os.chdir, previous)
        self.env = dict(os.environ, GIT_AUTHOR_NAME="RED fixture", GIT_COMMITTER_NAME="RED fixture",
                        GIT_AUTHOR_EMAIL="red@example.invalid", GIT_COMMITTER_EMAIL="red@example.invalid")
        self.git("init", "-q", "-b", "fixture")
        self.write("backend/internal/service/core.go", "package service\n")
        self.write("backend/internal/service/obsolete_test.go", "old test\n")
        self.new_modified = "backend/internal/handler/modified_test.go"
        self.new_deleted = "backend/internal/handler/deleted_test.go"
        self.write(self.new_modified, "old modification\n")
        self.write(self.new_deleted, "delete this test\n")
        self.base = self.commit("base")
        self.git("update-ref", "refs/remotes/origin/main", self.base)
        (self.repo / "backend/internal/service/obsolete_test.go").unlink()
        self.regression = "backend/internal/service/regression_test.go"
        self.fixture = "backend/internal/service/testdata/input.json"
        self.official = "backend/internal/service/official_new_test.go"
        self.prior_handler = "backend/internal/handler/imported_test.go"
        self.excluded_repo = "backend/internal/repository/imported_test.go"
        self.video_before = "backend/internal/handler/video_before_align_test.go"
        self.write(self.regression, "regression test unchanged after upstream import\n")
        self.write(self.fixture, '{"input":"same"}\n')
        self.source = self.commit("regression\n\nRED: ./internal/service TestRegression")
        self.write(self.official, "official test requiring newly imported production code\n")
        self.write(self.prior_handler, "independent handler includes this existing change\n")
        self.write(self.excluded_repo, "excluded repository test requires imported production code\n")
        self.git("add", ".")
        tree = self.git("write-tree")
        upstream = self.git("commit-tree", tree, "-p", self.base, "-m", "upstream")
        self.head = self.git("commit-tree", tree, "-p", self.source, "-p", upstream,
                             "-m", "merge\n\nRED-TEST-SOURCE: " + self.source)
        self.git("update-ref", "HEAD", self.head, self.source)
        self.marker = self.head
        self.commits = self.git("rev-list", "--topo-order", self.base + ".." + self.head).splitlines()
        self.targets = {("./internal/service", "TestRegression"): self.commits.index(self.source)}
        self.positive_packages = {"./internal/service": {self.commits.index(self.source)}}
        self.declarations = [(self.head, self.source)]

    def git(self, *args):
        return subprocess.run(["git", *args], env=self.env, check=True, capture_output=True, text=True).stdout.strip()

    def write(self, path, text):
        target = self.repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def commit(self, message):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", message)
        return self.git("rev-parse", "HEAD")

    def resolve(self, declarations=None, base=None, targets=None):
        history = red_check.RedHistory(
            self.commits, self.targets if targets is None else targets, [],
            self.declarations if declarations is None else declarations, self.positive_packages,
        )
        return red_check.select_history_paths(base or self.base, self.head, history)

    def actual_selection(self, head):
        history = red_check.read_history(self.base, head)
        return red_check.select_history_paths(self.base, head, history)

    def actual_changes(self, head):
        return red_check.collect_test_changes(self.base, head, self.actual_selection(head))

    def refresh_head(self, head):
        self.head = head
        self.commits = self.git("rev-list", "--topo-order", self.base + ".." + head).splitlines()
        index = self.commits.index(self.source)
        self.targets = {("./internal/service", "TestRegression"): index}
        self.positive_packages = {"./internal/service": {index}}

    def declare_target(self, pkg, name, commit):
        index = self.commits.index(commit)
        self.targets[(pkg, name)] = index
        self.positive_packages.setdefault(pkg, set()).add(index)

    def begin_independent_branch(self):
        # Match the real video branch: a separate first-parent history from
        # production, then import the snapshot marker through its second parent.
        self.git("checkout", "--detach", self.base)
        self.write(self.video_before, "independent pre-alignment test\n")
        self.commit("independent before alignment")
        self.git("merge", "--no-ff", "-m", "align independent with marker", self.marker)
        self.refresh_head(self.git("rev-parse", "HEAD"))

    def test_default_keeps_current_head_and_all_changed_tests(self):
        selections = self.resolve([])
        self.assertEqual({(self.base, self.head)}, selections["./internal/service"].ranges)
        removed, restored = red_check.collect_test_changes(self.base, self.head, selections)
        self.assertIn(self.official, restored)
        self.assertIn(self.regression, restored)
        self.assertIn("backend/internal/service/obsolete_test.go", removed)

    def test_import_snapshot_preserves_regression_and_fixture_but_excludes_new_official_tests(self):
        selections = self.resolve()
        self.assertEqual({(self.base, self.source)}, selections["./internal/service"].ranges)
        removed, restored = red_check.collect_test_changes(self.base, self.head, selections)
        self.assertEqual({self.regression, self.fixture}, set(restored))
        self.assertNotIn(self.official, restored)
        self.assertEqual(["backend/internal/service/obsolete_test.go"], removed)

    def test_bad_or_duplicate_marker_is_rejected(self):
        for declarations in [[(self.head, "bad")], self.declarations * 2]:
            with self.subTest(declarations=declarations), self.assertRaises(ValueError):
                self.resolve(declarations)

    def test_marker_must_belong_to_a_merge_and_match_its_first_parent(self):
        for declarations in [[(self.source, self.base)], [(self.head, self.base)]]:
            with self.subTest(declarations=declarations), self.assertRaises(ValueError):
                self.resolve(declarations)

    def test_snapshot_cannot_precede_production_baseline(self):
        with self.assertRaises(ValueError):
            self.resolve(base=self.head)

    def test_new_target_in_frozen_package_after_snapshot_is_rejected(self):
        self.begin_independent_branch()
        self.write("note.txt", "new regression\n")
        later = self.commit("later\n\nRED: ./internal/service TestNewRegression")
        self.refresh_head(later)
        self.declare_target("./internal/service", "TestNewRegression", later)
        with self.assertRaises(ValueError):
            self.resolve()

    def test_independent_package_after_merge_gets_all_head_changes(self):
        self.begin_independent_branch()
        added = "backend/internal/handler/new_test.go"
        fixture = "backend/internal/handler/testdata/input.json"
        self.write(added, "new test\n")
        self.write(fixture, "new fixture\n")
        self.write(self.new_modified, "modified test\n")
        (self.repo / self.new_deleted).unlink()
        later = self.commit("later\n\nRED: ./internal/handler TestNewRegression")
        self.refresh_head(later)
        self.declare_target("./internal/handler", "TestNewRegression", later)
        sources = self.resolve()
        self.assertEqual({(self.base, self.source)}, sources["./internal/service"].ranges)
        self.assertEqual({(self.base, later)}, sources["./internal/handler"].ranges)
        removed, restored = red_check.collect_test_changes(self.base, later, sources)
        self.assertEqual({"backend/internal/service/obsolete_test.go", self.new_deleted}, set(removed))
        self.assertEqual({self.regression, self.fixture, added, fixture, self.new_modified,
                          self.video_before, self.prior_handler}, set(restored))
        self.assertNotIn(self.official, restored)

    def test_withdraw_and_redeclare_frozen_package_is_rejected_by_main(self):
        self.begin_independent_branch()
        self.write("note.txt", "withdraw\n")
        self.commit("withdraw\n\nRED: 撤回 ./internal/service TestRegression")
        self.write("note.txt", "redeclare\n")
        self.commit("later\n\nRED: ./internal/service TestOther")
        with mock.patch.object(red_check, "run_target") as run_target, contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(1, red_check.main())
        self.assertIn("已锁定 RED 快照", output.getvalue())
        run_target.assert_not_called()

    def test_other_parent_declaration_cannot_use_head_source(self):
        marker = self.head
        tree = self.git("write-tree")
        side = self.git("commit-tree", tree, "-p", self.base, "-m", "side\n\nRED: ./internal/handler TestSide")
        merged = self.git("commit-tree", tree, "-p", marker, "-p", side, "-m", "merge side")
        self.git("update-ref", "HEAD", merged, marker)
        self.refresh_head(merged)
        self.declare_target("./internal/handler", "TestSide", side)
        with self.assertRaises(ValueError):
            self.resolve()

    def test_declaration_on_marker_itself_is_rejected_for_new_package(self):
        self.declare_target("./internal/handler", "TestAtMerge", self.head)
        with self.assertRaises(ValueError):
            self.resolve()

    def test_cross_source_fixture_scope_overlap_is_rejected(self):
        path = "backend/internal/service/testdata/nested/new_test.go"
        self.write(path, "new test\n")
        later = self.commit("later\n\nRED: ./internal/service/testdata/nested TestNested")
        self.refresh_head(later)
        self.declare_target("./internal/service/testdata/nested", "TestNested", later)
        with self.assertRaises(ValueError):
            self.resolve()

    def test_second_parent_target_remains_rejected(self):
        upstream = self.git("rev-parse", self.head + "^2")
        targets = {("./internal/service", "TestExcluded"): self.commits.index(upstream)}
        with self.assertRaises(ValueError):
            self.resolve(targets=targets)

    def test_continuation_adds_only_post_merge_targets_and_uses_head_bytes(self):
        later = "backend/internal/service/later_test.go"
        self.write(self.regression, "regression test plus later regression\n")
        self.write(later, "new regression after merge\n")
        head = self.commit("later regression\n\nRED: ./internal/service TestLater")
        commits = self.git("rev-list", "--topo-order", self.base + ".." + head).splitlines()
        targets = {("./internal/service", "TestRegression"): commits.index(self.source),
                   ("./internal/service", "TestLater"): commits.index(head)}
        history = red_check.read_history(self.base, head)
        self.assertEqual(targets, history.targets)
        self.assertEqual((self.marker, self.source), red_check.validate_snapshot(self.base, head, history))
        removed, restored = self.actual_changes(head)
        self.assertEqual({self.regression, self.fixture, later}, set(restored))
        self.assertNotIn(self.official, restored)
        self.assertEqual(["backend/internal/service/obsolete_test.go"], removed)
        with mock.patch.object(red_check, "run_target") as run, contextlib.redirect_stdout(io.StringIO()):
            seen = []
            def actual_check(module, pkg, name, tag):
                if module == self.repo / "backend":
                    self.assertEqual("unit", tag)
                    return "pass", 0, "", {}
                self.assertEqual("unit,red_old", tag)
                self.assertEqual((self.repo / self.regression).read_bytes(), (module.parent / self.regression).read_bytes())
                self.assertEqual((self.repo / later).read_bytes(), (module.parent / later).read_bytes())
                self.assertFalse((module.parent / self.official).exists())
                seen.append(name)
                return "fail", 1, "", {}
            run.side_effect = actual_check
            self.assertEqual(0, red_check.main())
            self.assertEqual({"TestRegression", "TestLater"}, set(seen))

    def test_old_side_tag_cannot_turn_an_unexecuted_target_into_red(self):
        with mock.patch.object(red_check, "run_target") as run, contextlib.redirect_stdout(io.StringIO()) as output:
            def actual_check(module, pkg, name, tag):
                if module == self.repo / "backend":
                    self.assertEqual("unit", tag)
                    return "pass", 0, "", {}
                self.assertEqual("unit,red_old", tag)
                return "not-run", 0, "", {}
            run.side_effect = actual_check
            self.assertEqual(1, red_check.main())
            self.assertIn("旧代码上没有执行到该测试", output.getvalue())

    def test_post_merge_target_in_another_package_does_not_relax_original_guard(self):
        self.write(self.regression, "unexpected changed old test\n")
        other = "backend/internal/handler/new_test.go"
        self.write(other, "new test\n")
        head = self.commit("new handler regression\n\nRED: ./internal/handler TestLater")
        with self.assertRaises(ValueError):
            self.actual_changes(head)

    def test_changed_regression_bytes_are_rejected(self):
        self.write(self.regression, "changed regression assertions\n")
        head = self.commit("change regression")
        with self.assertRaises(ValueError):
            self.actual_changes(head)

    def test_changed_fixture_bytes_are_rejected(self):
        self.write(self.fixture, '{"input":"changed"}\n')
        head = self.commit("change fixture")
        with self.assertRaises(ValueError):
            self.actual_changes(head)

    def test_changed_file_mode_is_rejected(self):
        (self.repo / self.regression).chmod(0o755)
        head = self.commit("change mode")
        with self.assertRaises(ValueError):
            self.actual_changes(head)

    def test_deleted_selected_file_is_rejected(self):
        (self.repo / self.regression).unlink()
        head = self.commit("delete regression")
        with self.assertRaises(ValueError):
            self.actual_changes(head)

    def parallel_parents(self):
        dev_new = "backend/internal/service/dev_new_test.go"
        dev_handler = "backend/internal/handler/dev_usage_test.go"
        dev_repo = "backend/internal/repository/dev_metric_test.go"
        dev_repo_fixture = "backend/internal/repository/testdata/dev_metric.json"
        self.write(self.regression, "original regression plus valid dev continuation\n")
        (self.repo / self.regression).chmod(0o755)
        self.write(dev_new, "dev continuation\n")
        self.write(dev_handler, "dev handler test\n")
        self.write(dev_repo, "dev repository regression\n")
        self.write(dev_repo_fixture, "dev repository fixture\n")
        dev = self.commit("dev continuation\n\nRED: ./internal/service TestLater\nRED: ./internal/handler TestUsage\nRED: ./internal/repository TestMetric")
        self.begin_independent_branch()
        video_new = "backend/internal/handler/video_new_test.go"
        video_fixture = "backend/internal/handler/testdata/input.json"
        excluded_video_repo = "backend/internal/repository/video_mapping_test.go"
        excluded_video_admin = "backend/internal/service/video_mapping_test.go"
        self.write(video_new, "video regression\n")
        self.write(video_fixture, "video fixture\n")
        (self.repo / video_fixture).chmod(0o755)
        self.write(self.new_modified, "video modified test\n")
        (self.repo / self.new_deleted).unlink()
        self.write(excluded_video_repo, "requires video repository changes\n")
        self.write(excluded_video_admin, "requires video admin changes\n")
        video = self.commit("video\n\nRED: ./internal/handler TestVideoH TestVideoS")
        removed = {"backend/internal/service/obsolete_test.go", self.new_deleted}
        restored = {self.regression, self.fixture, dev_new, dev_handler, dev_repo, dev_repo_fixture, self.video_before,
                    self.prior_handler, video_new, video_fixture, self.new_modified}
        excluded = {self.official, self.excluded_repo, excluded_video_repo, excluded_video_admin}
        return video, dev, removed, restored, excluded, video_fixture

    def test_parallel_join_retains_both_approved_sources_and_actual_overlay(self):
        video, dev, removed, restored, excluded, video_fixture = self.parallel_parents()
        self.assertEqual(self.marker, self.git("merge-base", video, dev))
        # Both sides are real, existing parent commits; no target is added on
        # the junction itself. A normal subsequent commit must retain it.
        self.git("merge", "--no-ff", "-m", "join branches", dev)
        merged = self.git("rev-parse", "HEAD")
        self.write("note.txt", "ordinary successor\n")
        head = self.commit("ordinary successor")
        selected = self.actual_selection(head)
        self.assertEqual({(self.base, self.source), (self.marker, dev)}, selected["./internal/service"].ranges)
        self.assertEqual({(self.base, video), (self.base, self.source), (self.marker, dev)}, selected["./internal/handler"].ranges)
        self.assertEqual({(self.base, self.source), (self.marker, dev)}, selected["./internal/repository"].ranges)
        delete_paths, restore_paths = self.actual_changes(head)
        self.assertEqual(removed, set(delete_paths))
        self.assertEqual(restored, set(restore_paths))
        self.assertTrue(excluded.isdisjoint(restore_paths))
        self.assertEqual((merged, video, dev), red_check.parallel_join(self.base, head, self.marker))
        targets = {"TestRegression", "TestLater", "TestUsage", "TestMetric", "TestVideoH", "TestVideoS"}
        seen = set()
        def actual_check(module, pkg, name, tag):
            if module == self.repo / "backend":
                self.assertEqual("unit", tag)
                return "pass", 0, "", {}
            self.assertEqual("unit,red_old", tag)
            for path in restored:
                self.assertEqual((self.repo / path).read_bytes(), (module.parent / path).read_bytes(), path)
            self.assertEqual(0o755, (module.parent / video_fixture).stat().st_mode & 0o777)
            self.assertEqual(0o755, (module.parent / self.regression).stat().st_mode & 0o777)
            for path in removed | excluded:
                self.assertFalse((module.parent / path).exists(), path)
            seen.add(name)
            return "fail", 1, "", {}
        with mock.patch.object(red_check, "run_target", side_effect=actual_check), contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(0, red_check.main())
        self.assertEqual(targets, seen)
        self.assertIn(merged, output.getvalue())

    def test_parallel_join_followup_uses_only_post_join_delta(self):
        _, dev, removed, restored, excluded, _ = self.parallel_parents()
        self.git("merge", "--no-ff", "-m", "join branches", dev)
        merge = self.git("rev-parse", "HEAD")
        new_repo_test = "backend/internal/repository/followup_test.go"
        self.write(new_repo_test, "new followup regression\n")
        self.write(self.regression, "later unauthorized change in different package\n")
        bad = self.commit("repo followup\n\nRED: ./internal/repository TestFollowup")
        with self.assertRaisesRegex(ValueError, "已被修改"):
            self.actual_changes(bad)
        # Restore selected bytes. A later normal commit can carry the
        # authorized repository addition without pulling pre-join exclusions.
        self.write(self.regression, "original regression plus valid dev continuation\n")
        head = self.commit("restore unrelated selected test")
        delete_paths, restore_paths = self.actual_changes(head)
        self.assertEqual(removed, set(delete_paths))
        self.assertEqual(restored | {new_repo_test}, set(restore_paths))
        self.assertTrue(excluded.isdisjoint(restore_paths))
        self.assertIn((merge, head), self.actual_selection(head)["./internal/repository"].ranges)

    def test_red_child_evidence_uses_existing_json_events(self):
        name = "TestVideoRelaySubmitRejectsUnavailableGroupModel"
        events = [
            {"Test": name + "/unknown", "Action": "output", "Output": "fixture output not printed on passing RED gate"},
            {"Test": name + "/unknown", "Action": "fail"},
            {"Test": name + "/incompatible_specs", "Action": "fail"},
            {"Test": name, "Action": "fail"},
        ]
        proc = subprocess.CompletedProcess([], 1, "\n".join(json.dumps(e) for e in events), "")
        with mock.patch.object(red_check.subprocess, "run", return_value=proc) as run:
            result, code, _, children = red_check.run_target(self.repo / "backend", "./internal/handler", name, "unit")
        self.assertEqual(("fail", 1), (result, code))
        self.assertEqual({name+"/unknown":"fail", name+"/incompatible_specs":"fail"}, children)
        run.assert_called_once()

    def test_q6_exact_direction_mode_and_history_only(self):
        path = red_check.Q6_PATH
        new = subprocess.run(["git", "-C", str(self.project_root), "show", red_check.T_FROZEN + ":" + path],
                             check=True, capture_output=True, text=True).stdout
        intermediate = new.replace(
            "Available options include 480p at 5–30 seconds. 可尝试 480p 的 5–30 秒。本次未提交、未扣费。",
            "No available video route supports these seconds and resolution. 没有可用的视频线路支持这个秒数和分辨率，本次未扣费。")
        old = intermediate.replace('"1440i"', '"1440p"')
        self.assertNotEqual(old, new)
        self.write(path, old)
        frozen = self.commit("old Q6 fixture")
        self.assertEqual(red_check.Q6_OLD, red_check.file_state(frozen, path))
        self.write(path, intermediate)
        partial = self.commit("intermediate Q6 only")
        self.assertEqual("100644 blob da6f1586771d0e21f06bebbd5854ba1d390a1887", red_check.file_state(partial, path))
        self.write(path, new)
        head = self.commit("approved Q6 and P")
        self.assertEqual(red_check.Q6_NEW, red_check.file_state(head, path))
        with mock.patch.object(red_check, "Q6_JOIN", frozen), mock.patch.object(red_check, "Q6_FROZEN", frozen):
            red_check.require_same_joined_test_paths(frozen, frozen, {path, self.regression})
            red_check.require_same_joined_test_paths(frozen, head, {path, self.regression})
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(frozen, partial, {path})
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(head, frozen, {path})
            self.write(self.regression, "extra change")
            extra = self.commit("also modified unrelated test")
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(frozen, extra, {path, self.regression})
            self.write(path, new + "\n")
            other = self.commit("extra byte")
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(frozen, other, {path})
            self.write(path, new)
            (self.repo / path).chmod(0o755)
            mode = self.commit("mode changed")
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(frozen, mode, {path})
            (self.repo / path).unlink()
            deleted = self.commit("deleted selected file")
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(frozen, deleted, {path})
        with self.assertRaises(ValueError):
            red_check.require_same_joined_test_paths(frozen, head, {path})

    def test_q6_parallel_join_keeps_selected_path_and_excludes_new_api(self):
        _, dev, removed, restored, excluded, _ = self.parallel_parents()
        path = red_check.Q6_PATH
        new = subprocess.run(["git", "-C", str(self.project_root), "show", red_check.T_FROZEN + ":" + path],
                             check=True, capture_output=True, text=True).stdout
        intermediate = new.replace(
            "Available options include 480p at 5–30 seconds. 可尝试 480p 的 5–30 秒。本次未提交、未扣费。",
            "No available video route supports these seconds and resolution. 没有可用的视频线路支持这个秒数和分辨率，本次未扣费。")
        old = intermediate.replace('"1440i"', '"1440p"')
        self.write(path, old)
        self.commit("include old video file\n\nRED: ./internal/handler TestVideoQ6")
        self.git("merge", "--no-ff", "-m", "join Q6 fixture branches", dev)
        merge = self.git("rev-parse", "HEAD")
        self.write("phase.txt", "frozen")
        frozen = self.commit("frozen predecessor")
        self.write(path, new)
        api_test = "backend/internal/handler/new_api_video_test.go"
        self.write(api_test, "depends on new production method")
        head = self.commit("Q6 continuation")
        with mock.patch.object(red_check, "Q6_JOIN", merge), mock.patch.object(red_check, "Q6_FROZEN", frozen):
            delete_paths, restore_paths = self.actual_changes(head)
            self.assertEqual(removed, set(delete_paths))
            self.assertEqual(restored | {path}, set(restore_paths))
            self.assertTrue((excluded | {api_test}).isdisjoint(restore_paths))
            with mock.patch.object(red_check, "Q6_FROZEN", self.source):
                # Source is an ancestor, so use a real unrelated descendant.
                self.git("checkout", "--detach", self.base)
                self.write("unrelated.txt", "different history")
                unrelated = self.commit("different history")
                with mock.patch.object(red_check, "Q6_FROZEN", unrelated), self.assertRaises(ValueError):
                    self.actual_changes(head)

    def test_t_outer_join_preserves_inner_q6_guard_and_exact_head(self):
        _, dev, removed, restored, excluded, _ = self.parallel_parents()
        path = red_check.Q6_PATH
        q6 = subprocess.run(["git", "-C", str(self.project_root), "show", red_check.T_FROZEN + ":" + path],
                            check=True, capture_output=True, text=True).stdout
        # This is the historical B5 fixture, not a claim that every later
        # authorized continuation must leave the working-tree test unchanged.
        # Keep the exact original blob, mode and negative guard assertions.
        final_blob = red_check.T_NEW.rsplit(" ", 1)[1]
        final = subprocess.run(["git", "-C", str(self.project_root), "cat-file", "blob", final_blob],
                               check=True, capture_output=True, text=True).stdout
        intermediate = q6.replace(
            "Available options include 480p at 5–30 seconds. 可尝试 480p 的 5–30 秒。本次未提交、未扣费。",
            "No available video route supports these seconds and resolution. 没有可用的视频线路支持这个秒数和分辨率，本次未扣费。")
        old = intermediate.replace('"1440i"', '"1440p"')
        self.write(path, old)
        self.commit("original selected handler\n\nRED: ./internal/handler TestVideoQ6")
        self.git("merge", "--no-ff", "-m", "inner join", dev)
        inner = self.git("rev-parse", "HEAD")
        self.write("phase.txt", "q6 frozen")
        q6_frozen = self.commit("q6 frozen")
        self.write(path, q6)
        left = self.commit("approved Q6 and P")
        self.git("checkout", "--detach", dev)
        self.write("dev-phase.txt", "dev advance")
        right = self.commit("dev advance")
        self.git("checkout", "--detach", left)
        self.git("merge", "--no-ff", "-m", "outer join", right)
        outer = self.git("rev-parse", "HEAD")
        self.write("phase.txt", "T frozen")
        frozen = self.commit("T frozen")
        self.write(path, final)
        extra_test = "backend/internal/handler/new_t_test.go"
        self.write(extra_test, "new API fixture must stay out of old code")
        head = self.commit("T success-case changes")
        self.assertEqual(red_check.T_NEW, red_check.file_state(head, path))
        with mock.patch.object(red_check, "Q6_JOIN", inner), mock.patch.object(red_check, "Q6_FROZEN", q6_frozen), \
                mock.patch.object(red_check, "T_JOIN", outer), mock.patch.object(red_check, "T_FROZEN", frozen):
            delete_paths, restore_paths = self.actual_changes(head)
            self.assertEqual(removed, set(delete_paths))
            self.assertEqual(restored | {path}, set(restore_paths))
            self.assertTrue((excluded | {extra_test}).isdisjoint(restore_paths))
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(inner, head, {path})
            with self.assertRaises(ValueError):
                red_check.require_same_joined_test_paths(outer, head, {path, extra_test})
            with mock.patch.object(red_check, "T_FROZEN", left), self.assertRaises(ValueError):
                self.actual_changes(head)
            self.write(path, final + "\n")
            with self.assertRaises(ValueError):
                self.actual_changes(self.commit("wrong blob"))
            self.write(path, final)
            (self.repo / path).chmod(0o755)
            with self.assertRaises(ValueError):
                self.actual_changes(self.commit("wrong mode"))
            (self.repo / path).unlink()
            with self.assertRaises(ValueError):
                self.actual_changes(self.commit("deleted path"))

    def test_parallel_join_cannot_modify_selected_path_in_merge_itself(self):
        _, dev, _, _, _, _ = self.parallel_parents()
        self.git("merge", "--no-commit", "--no-ff", dev)
        self.write(self.regression, "unauthorized merge-only rewrite\n")
        head = self.commit("join with changed selected source")
        with self.assertRaisesRegex(ValueError, "汇合修改了两父已选中"):
            self.actual_changes(head)

    def test_parallel_join_rejects_unselected_other_parent_change_to_same_path(self):
        _, dev, _, _, _, _ = self.parallel_parents()
        # dev has a repository target and selected file. The video side
        # changes the same path but has no repository RED target.
        path = "backend/internal/repository/dev_metric_test.go"
        self.write(path, "unselected video alteration\n")
        other = self.commit("unselected change")
        # Build a two-parent merge with the dev bytes at this conflicting path.
        # Even if a merge happens to choose the approved bytes, the other
        # parent's non-attributed change is not legal provenance.
        self.git("checkout", dev, "--", self.regression,
                 "backend/internal/service/dev_new_test.go", "backend/internal/handler/dev_usage_test.go",
                 "backend/internal/repository/testdata/dev_metric.json")
        self.write(path, "dev repository regression\n")
        self.git("add", "-A")
        tree = self.git("write-tree")
        head = self.git("commit-tree", tree, "-p", other, "-p", dev, "-m", "join conflicting source")
        with self.assertRaisesRegex(ValueError, "未归属的同路径变更"):
            self.actual_changes(head)

    def test_video_speech_exact_join_retains_actual_selected_source(self):
        common, left, right = red_check.VIDEO_SPEECH_JOIN_PARENTS
        merge = "fixture-merge"
        scoped = red_check.VIDEO_SPEECH_SCOPED_PATH
        duplicate = red_check.VIDEO_SPEECH_DUPLICATE_PATH
        retained = red_check.VIDEO_SPEECH_RETAINED_PATH
        left_paths, right_paths = {retained}, {scoped, duplicate}
        state = {}
        for path, values in (
            (scoped, red_check.VIDEO_SPEECH_SCOPED_STATES),
            (duplicate, (None, None, red_check.VIDEO_SPEECH_DUPLICATE_STATE, None)),
            (retained, (None, red_check.VIDEO_SPEECH_RETAINED_STATE, None, red_check.VIDEO_SPEECH_RETAINED_STATE)),
        ):
            state.update({(commit, path): value for commit, value in zip((common, left, right, merge), values)})
        with mock.patch.object(red_check, "file_state", side_effect=lambda commit, path: state.get((commit, path))):
            red_check.verify_join_paths(common, left, right, merge, left_paths, right_paths)
            # Both sources remain selected, including the one exact merged
            # test. No generic acceptance of changed leaf entries or parents.
            for key, value in (
                ((merge, scoped), "100755 blob different"),
                ((left, scoped), "100644 blob different"),
                ((right, scoped), "100644 blob different"),
                ((merge, duplicate), red_check.VIDEO_SPEECH_DUPLICATE_STATE),
                ((merge, retained), None),
            ):
                with self.subTest(key=key):
                    saved = state[key]
                    state[key] = value
                    try:
                        with self.assertRaises(ValueError):
                            red_check.verify_join_paths(common, left, right, merge, left_paths, right_paths)
                    finally:
                        state[key] = saved
            changed_parent = "other-parent"
            for path in (scoped, duplicate, retained):
                state[changed_parent, path] = state[left, path]
            with self.assertRaises(ValueError):
                red_check.verify_join_paths(common, changed_parent, right, merge, left_paths, right_paths)
            with self.assertRaises(ValueError):
                red_check.verify_join_paths(common, left, right, merge, left_paths | {scoped}, right_paths)
            extra = "backend/internal/service/ordinary_test.go"
            state[right, extra] = "100644 blob expected"
            state[merge, extra] = "100644 blob unexpected"
            with self.assertRaises(ValueError):
                red_check.verify_join_paths(common, left, right, merge, left_paths, right_paths | {extra})

    def test_invalid_marker_fails_even_when_there_are_no_red_targets(self):
        self.write("note.txt", "invalid second marker\n")
        self.commit("invalid marker\n\nRED-TEST-SOURCE: bad")
        with mock.patch.object(red_check, "red_lines", return_value=[]), \
                mock.patch.object(red_check, "run_target") as run_target, \
                contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(1, red_check.main())
        self.assertIn("::error::", output.getvalue())
        run_target.assert_not_called()


if __name__ == "__main__":
    unittest.main()
