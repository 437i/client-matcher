import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "review-pack.sh"


def base_env(extra=None):
    env = os.environ.copy()
    env["GIT_CONFIG_GLOBAL"] = os.devnull
    env["GIT_CONFIG_NOSYSTEM"] = "1"
    env.pop("GIT_CONFIG_SYSTEM", None)
    if extra:
        env.update(extra)
    return env


def run_git(args, cwd):
    return subprocess.run(
        ["git", *args],
        cwd=cwd,
        text=True,
        capture_output=True,
        check=True,
        env=base_env(),
    )


class ReviewPackTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        run_git(["init", "-q"], self.repo)
        run_git(["config", "user.email", "test@example.com"], self.repo)
        run_git(["config", "user.name", "Test"], self.repo)

    def tearDown(self):
        self.tmp.cleanup()

    def write(self, rel, content):
        path = self.repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        if isinstance(content, bytes):
            path.write_bytes(content)
        else:
            path.write_text(content, encoding="utf-8")
        return path

    def run_pack(self, *args, env=None):
        return subprocess.run(
            ["sh", str(SCRIPT), *args],
            cwd=self.repo,
            text=True,
            capture_output=True,
            env=base_env(env),
        )

    def test_filters_sensitive_tracked_staged_and_untracked_content(self):
        self.write("src/app.txt", "old app\n")
        self.write("src/staged.txt", "old staged\n")
        self.write("space name.txt", "old spaced\n")
        self.write(".env", "PLACEHOLDER=1\n")
        self.write("auth.json", '{"token": "old"}\n')
        self.write("data/private.csv", "old csv\n")
        run_git(["add", "-f", "."], self.repo)
        run_git(["commit", "-qm", "init"], self.repo)

        self.write("src/app.txt", "new visible tracked line\n")
        self.write("src/staged.txt", "new visible staged line\n")
        self.write("space name.txt", "new visible spaced line\n")
        run_git(["add", "src/staged.txt"], self.repo)

        self.write(".env", "TRACKED_ENV_SECRET=leak-env\n")
        self.write("auth.json", '{"token": "leak-auth"}\n')
        self.write("data/private.csv", "leak-data\n")
        self.write("secrets/key.txt", "leak-staged-secret\n")
        run_git(["add", "-f", "secrets/key.txt"], self.repo)

        self.write("new.txt", "new visible untracked line\n")
        self.write(".env.example", "EXAMPLE_VISIBLE=1\n")
        self.write("backend/secrets.go", "visible secret helper source\n")
        self.write("credentials_test.go", "visible credentials test source\n")
        self.write(".env.local", "leak-env-local\n")
        self.write("config/.env", "leak-nested-env\n")
        self.write("frontend/.npmrc", "//registry/:_authToken=leak-npmrc\n")
        self.write("config/secret.yaml", "password: leak-secret-yaml\n")
        self.write(".pgpass", "db:5432:*:user:leak-pgpass\n")
        self.write("config.local.json", '{"api": "leak-local-json"}\n')
        self.write("data/untracked-private.csv", "leak-untracked-data\n")
        self.write("image.png", b"\x89PNG\r\n\x1a\nbinary")

        result = self.run_pack("--no-principles", "--no-domain")
        self.assertEqual(result.returncode, 0, result.stderr)
        out = result.stdout
        self.assertIn("=== COVERAGE GAPS ===", out)
        self.assertIn("=== END REVIEW PACK ===", out)
        self.assertIn("new visible tracked line", out)
        self.assertIn("new visible staged line", out)
        self.assertIn("new visible spaced line", out)
        self.assertIn("new visible untracked line", out)
        self.assertIn("EXAMPLE_VISIBLE=1", out)
        self.assertIn("visible secret helper source", out)
        self.assertIn("visible credentials test source", out)
        for leak in (
            "leak-env\n",
            "leak-auth",
            "leak-data",
            "leak-staged-secret",
            "leak-env-local",
            "leak-nested-env",
            "leak-npmrc",
            "leak-secret-yaml",
            "leak-pgpass",
            "leak-local-json",
            "leak-untracked-data",
        ):
            self.assertNotIn(leak.strip(), out)
        for marker in (
            "SKIPPED: .env",
            "SKIPPED: auth.json",
            "SKIPPED: data/private.csv",
            "SKIPPED: secrets/key.txt",
            "SKIPPED: .env.local",
            "SKIPPED: config/.env",
            "SKIPPED: frontend/.npmrc",
            "SKIPPED: config/secret.yaml",
            "SKIPPED: .pgpass",
            "SKIPPED: config.local.json",
            "SKIPPED: image.png",
        ):
            self.assertIn(marker, out)
        self.assertNotIn("SKIPPED: .env.example", out)
        self.assertNotIn("SKIPPED: backend/secrets.go", out)

    def test_include_override_marks_restricted_path(self):
        self.write("secrets/key.txt", "explicit content\n")
        self.write("normal.txt", "normal content\n")
        outside = self.root / "outside-target.txt"
        outside.write_text("outside symlink target content\n", encoding="utf-8")
        link = self.repo / "secrets" / "link.txt"
        link.parent.mkdir(parents=True, exist_ok=True)
        os.symlink(outside, link)
        result = self.run_pack(
            "--no-principles",
            "--no-domain",
            "--include",
            "secrets/key.txt",
            "--include",
            "secrets/link.txt",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("explicit content", result.stdout)
        self.assertIn("INCLUDED BY REQUEST: secrets/key.txt", result.stdout)
        self.assertNotIn("INCLUDED BY REQUEST: secrets/link.txt", result.stdout)
        self.assertNotIn("outside symlink target content", result.stdout)
        self.assertIn("SKIPPED: secrets/link.txt", result.stdout)

    def test_deleted_and_spaced_tracked_file(self):
        self.write("deleted.txt", "to be deleted\n")
        self.write("space name.txt", "old\n")
        run_git(["add", "."], self.repo)
        run_git(["commit", "-qm", "init"], self.repo)
        (self.repo / "deleted.txt").unlink()
        self.write("space name.txt", "new spaced content\n")
        result = self.run_pack("--no-principles", "--no-domain")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("deleted file mode", result.stdout)
        self.assertIn("new spaced content", result.stdout)

    def test_change_option_reads_specs_and_rejects_bad_name(self):
        self.write("openspec/changes/demo/proposal.md", "proposal text\n")
        self.write("openspec/changes/demo/tasks.md", "tasks text\n")
        self.write("openspec/changes/demo/specs/sample/spec.md", "spec text\n")
        result = self.run_pack(
            "--no-principles", "--no-domain", "--change", "demo"
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("proposal text", result.stdout)
        self.assertIn("tasks text", result.stdout)
        self.assertIn("spec text", result.stdout)
        bad = self.run_pack(
            "--no-principles", "--no-domain", "--change", "../outside"
        )
        self.assertEqual(bad.returncode, 2)

    def test_git_failure_is_fatal(self):
        self.write("a.txt", "base\n")
        run_git(["add", "a.txt"], self.repo)
        run_git(["commit", "-qm", "init"], self.repo)
        self.write("a.txt", "changed\n")

        real_git = shutil.which("git")
        self.assertIsNotNone(real_git)
        fake_bin = self.root / "bin"
        fake_bin.mkdir()
        fake_git = fake_bin / "git"
        fake_git.write_text(
            "#!/bin/sh\n"
            "for arg in \"$@\"; do\n"
            "  if [ \"$arg\" = \"--name-only\" ]; then\n"
            "    echo 'simulated git failure' >&2\n"
            "    exit 128\n"
            "  fi\n"
            "done\n"
            f"exec {real_git!r} \"$@\"\n",
            encoding="utf-8",
        )
        fake_git.chmod(0o755)

        env = {"PATH": f"{fake_bin}:{os.environ.get('PATH', '')}"}
        result = self.run_pack("--no-principles", "--no-domain", env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("git diff --name-only failed", result.stderr)
        self.assertNotIn("=== END REVIEW PACK ===", result.stdout)

    def test_head_resolution_error_is_not_treated_as_unborn(self):
        self.write("a.txt", "base\n")
        run_git(["add", "a.txt"], self.repo)
        run_git(["commit", "-qm", "init"], self.repo)

        real_git = shutil.which("git")
        self.assertIsNotNone(real_git)
        fake_bin = self.root / "bin-head"
        fake_bin.mkdir()
        fake_git = fake_bin / "git"
        fake_git.write_text(
            "#!/bin/sh\n"
            "for arg in \"$@\"; do\n"
            "  if [ \"$arg\" = \"--verify\" ]; then\n"
            "    echo 'simulated head error' >&2\n"
            "    exit 128\n"
            "  fi\n"
            "done\n"
            f"exec {real_git!r} \"$@\"\n",
            encoding="utf-8",
        )
        fake_git.chmod(0o755)

        env = {"PATH": f"{fake_bin}:{os.environ.get('PATH', '')}"}
        result = self.run_pack("--no-principles", "--no-domain", env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("cannot resolve HEAD", result.stderr)
        self.assertNotIn("=== END REVIEW PACK ===", result.stdout)

    def test_nonregular_rule_file_is_skipped_in_summary_and_content(self):
        outside = self.root / "outside-rules.md"
        outside.write_text("outside rules content\n", encoding="utf-8")
        rules_dir = self.repo / "rules"
        rules_dir.mkdir()
        os.symlink(outside, rules_dir / "product-principles.md")
        result = self.run_pack("--no-domain")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(
            "untracked: rules/product-principles.md — missing or non-regular file",
            result.stdout,
        )
        self.assertIn(
            "SKIPPED: rules/product-principles.md — missing or non-regular file",
            result.stdout,
        )
        self.assertNotIn("outside rules content", result.stdout)

    def test_unborn_repository_handles_staged_and_untracked(self):
        self.write("staged.txt", "staged content\n")
        run_git(["add", "staged.txt"], self.repo)
        self.write("untracked.txt", "untracked content\n")

        result = self.run_pack("--no-principles", "--no-domain")
        self.assertEqual(result.returncode, 0, result.stderr)
        out = result.stdout
        self.assertIn("Base revision: unborn", out)
        self.assertIn("staged content", out)
        self.assertIn("untracked content", out)

    def test_unborn_repository_skips_missing_staged_file(self):
        self.write("missing.txt", "staged then removed\n")
        run_git(["add", "missing.txt"], self.repo)
        (self.repo / "missing.txt").unlink()

        result = self.run_pack(
            "--no-principles", "--no-domain", "--include", "missing.txt"
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        out = result.stdout
        self.assertIn("=== END REVIEW PACK ===", out)
        self.assertIn(
            "tracked: missing.txt — missing or non-regular file (content skipped)",
            out,
        )
        self.assertIn(
            "SKIPPED: missing.txt — missing or non-regular file",
            out,
        )
        self.assertNotIn("(no skipped content)", out)
        self.assertNotIn("INCLUDED BY REQUEST: missing.txt", out)
        self.assertNotIn("Could not access", out + result.stderr)

    def test_head_error_with_zero_commits_is_not_unborn(self):
        real_git = shutil.which("git")
        self.assertIsNotNone(real_git)
        fake_bin = self.root / "bin-zero"
        fake_bin.mkdir()
        fake_git = fake_bin / "git"
        fake_git.write_text(
            "#!/bin/sh\n"
            "for arg in \"$@\"; do\n"
            "  if [ \"$arg\" = \"--verify\" ]; then\n"
            "    echo 'simulated head error' >&2\n"
            "    exit 128\n"
            "  fi\n"
            "done\n"
            f"exec {real_git!r} \"$@\"\n",
            encoding="utf-8",
        )
        fake_git.chmod(0o755)

        env = {"PATH": f"{fake_bin}:{os.environ.get('PATH', '')}"}
        result = self.run_pack("--no-principles", "--no-domain", env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("cannot resolve HEAD", result.stderr)
        self.assertNotIn("=== END REVIEW PACK ===", result.stdout)


if __name__ == "__main__":
    unittest.main()
