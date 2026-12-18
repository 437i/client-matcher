import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class AgentInfrastructureTests(unittest.TestCase):
    def read(self, rel):
        return (ROOT / rel).read_text(encoding="utf-8")

    def frontmatter(self, rel):
        text = self.read(rel)
        match = re.match(r"^---\n(.*?)\n---\n", text, re.S)
        self.assertIsNotNone(match, f"missing frontmatter in {rel}")
        return match.group(1), text

    def test_opencode_instructions_are_trimmed(self):
        config = json.loads(self.read("opencode.json"))
        self.assertEqual(
            config["instructions"],
            [
                "rules/product-principles.md",
                "rules/data-safety.md",
                "rules/architecture.md",
            ],
        )

    def test_reviewer_agents_are_inline_and_readonly(self):
        for rel, expected_steps in (
            (".opencode/agents/reviewer.md", "3"),
            (".opencode/agents/frontend-reviewer.md", "4"),
        ):
            fm, body = self.frontmatter(rel)
            self.assertIn(f"steps: {expected_steps}", fm)
            for line in (
                "read: deny",
                "edit: deny",
                "bash: deny",
                "task: deny",
                "skill: deny",
                "external_directory: deny",
                "webfetch: deny",
                "websearch: deny",
            ):
                self.assertIn(line, fm, f"{rel}: missing {line}")
            self.assertNotIn("Загрузи", body)
            self.assertIn("read-only", body.lower())

    def test_scout_agent_is_readonly_and_uses_free_model(self):
        fm, body = self.frontmatter(".opencode/agents/scout.md")
        self.assertIn("mode: subagent", fm)
        self.assertIn("model: opencode/deepseek-v4.1-flash-free", fm)
        self.assertIn("steps: 10", fm)
        for line in (
            "edit: deny",
            "bash: deny",
            "task: deny",
            "skill: deny",
            "external_directory: deny",
            "webfetch: deny",
            "websearch: deny",
        ):
            self.assertIn(line, fm)
        coordinator_fm, _ = self.frontmatter(".opencode/agents/coordinator.md")
        self.assertIn("scout: allow", coordinator_fm)
        self.assertIn("Статус: COMPLETE / PARTIAL / BLOCKED", body)
        self.assertIn("read-only", body)

    def test_coordinator_can_invoke_both_reviewers(self):
        fm, _ = self.frontmatter(".opencode/agents/coordinator.md")
        permissions = {line.strip() for line in fm.splitlines()}
        self.assertIn('"*": deny', permissions)
        self.assertIn("reviewer: allow", permissions)
        self.assertIn("frontend-reviewer: allow", permissions)

    def test_modern_web_guidance_and_one_off_script_removed(self):
        self.assertFalse((ROOT / ".agents/skills/modern-web-guidance").exists())
        self.assertFalse((ROOT / "skills-lock.json").exists())
        self.assertFalse((ROOT / "scripts/finalize_agent_skills.py").exists())

    def test_ci_and_codex_guardrails_exist(self):
        ci = self.read(".github/workflows/ci.yml")
        for fragment in (
            "gofmt",
            "go test -race ./...",
            "npm ci",
            "openspec",
            "test_*.py",
        ):
            self.assertIn(fragment, ci)
        self.assertTrue((ROOT / ".codex/config.toml").is_file())
        rules = self.read(".codex/rules/default.rules")
        for pattern in (
            'pattern = ["git", "push"]',
            'pattern = ["git", "commit"]',
            'pattern = ["git", "restore"]',
            'pattern = ["git", "stash"]',
            'pattern = ["docker", "compose", "down", "-v"]',
            'pattern = ["docker", "compose", "down"]',
        ):
            self.assertIn(pattern, rules)
        self.assertGreaterEqual(rules.count('decision = "forbidden"'), 10)

    def test_openspec_archive_directory_exists(self):
        self.assertTrue((ROOT / "openspec/changes/archive").is_dir())


if __name__ == "__main__":
    unittest.main()
