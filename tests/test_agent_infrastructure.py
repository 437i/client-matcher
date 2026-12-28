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

    def permissions(self, fm, rel="frontmatter"):
        lines = fm.splitlines()
        if "permissions:" not in lines:
            self.fail(f"{rel}: missing permissions block")
        start = lines.index("permissions:")
        rules = []
        current = None
        for line in lines[start + 1 :]:
            if not line.startswith(" "):
                break
            stripped = line.strip()
            if stripped.startswith("- "):
                current = {}
                rules.append(current)
                stripped = stripped[2:]
            self.assertIsNotNone(current, f"{rel}: unexpected permissions line: {line}")
            key, _, value = stripped.partition(":")
            value = value.strip()
            if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
                value = value[1:-1]
            current[key.strip()] = value
        self.assertTrue(rules, f"{rel}: empty permissions block")
        return rules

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
            rules = self.permissions(fm, rel)
            for action in (
                "read",
                "glob",
                "grep",
                "list",
                "edit",
                "shell",
                "subagent",
                "skill",
                "external_directory",
                "webfetch",
                "websearch",
                "todowrite",
            ):
                self.assertIn(
                    {"action": action, "resource": "*", "effect": "deny"},
                    rules,
                    f"{rel}: missing deny rule for {action}",
                )
            self.assertNotIn("Загрузи", body)
            self.assertIn("read-only", body.lower())

    def test_scout_agent_is_readonly_and_uses_free_model(self):
        fm, body = self.frontmatter(".opencode/agents/scout.md")
        self.assertIn("mode: subagent", fm)
        self.assertIn("model: opencode/deepseek-v4.1-flash-free#scout", fm)
        self.assertIn("steps: 10", fm)
        rules = self.permissions(fm, ".opencode/agents/scout.md")
        for action in (
            "edit",
            "shell",
            "subagent",
            "skill",
            "external_directory",
            "webfetch",
            "websearch",
            "todowrite",
        ):
            self.assertIn(
                {"action": action, "resource": "*", "effect": "deny"},
                rules,
                f".opencode/agents/scout.md: missing deny rule for {action}",
            )
        self.assertFalse(
            any(rule["action"] == "read" and rule["effect"] == "deny" for rule in rules),
            "scout must not deny read access",
        )
        coordinator_fm, _ = self.frontmatter(".opencode/agents/coordinator.md")
        coordinator_rules = self.permissions(
            coordinator_fm, ".opencode/agents/coordinator.md"
        )
        self.assertIn(
            {"action": "subagent", "resource": "scout", "effect": "allow"},
            coordinator_rules,
        )
        self.assertIn("Статус: COMPLETE / PARTIAL / BLOCKED", body)
        self.assertIn("read-only", body)

    def test_local_qwen_executor_is_patch_only(self):
        rel = ".opencode/agents/local-qwen-test-executor.md"
        fm, body = self.frontmatter(rel)
        self.assertIn("mode: subagent", fm)
        self.assertIn("model: rapid-mlx/qwen359", fm)
        rules = self.permissions(fm, rel)
        for action in (
            "edit",
            "shell",
            "subagent",
            "skill",
            "external_directory",
            "webfetch",
            "websearch",
            "todowrite",
        ):
            self.assertIn(
                {"action": action, "resource": "*", "effect": "deny"},
                rules,
                f"{rel}: missing deny rule for {action}",
            )
        for pattern in (
            ".env*",
            "**/.env*",
            "**/auth.json",
            "**/credentials*",
            "**/*.pem",
            "**/*.key",
        ):
            self.assertIn(
                {"action": "read", "resource": pattern, "effect": "deny"},
                rules,
                f"{rel}: missing read deny for {pattern}",
            )
        for action in ("edit", "shell"):
            self.assertFalse(
                any(rule["action"] == action and rule["effect"] == "allow" for rule in rules),
                f"{rel}: {action} must not be allowed for any resource",
            )
        coordinator_fm, _ = self.frontmatter(".opencode/agents/coordinator.md")
        coordinator_rules = self.permissions(
            coordinator_fm, ".opencode/agents/coordinator.md"
        )
        self.assertIn(
            {
                "action": "subagent",
                "resource": "local-qwen-test-executor",
                "effect": "allow",
            },
            coordinator_rules,
        )
        self.assertIn("unified diff", body)

    def test_coordinator_can_invoke_both_reviewers(self):
        rel = ".opencode/agents/coordinator.md"
        fm, _ = self.frontmatter(rel)
        rules = self.permissions(fm, rel)
        deny_all = {"action": "subagent", "resource": "*", "effect": "deny"}
        self.assertIn(deny_all, rules)
        deny_index = rules.index(deny_all)
        for name in ("reviewer", "frontend-reviewer"):
            allow_rule = {"action": "subagent", "resource": name, "effect": "allow"}
            self.assertIn(allow_rule, rules)
            self.assertLess(
                deny_index,
                rules.index(allow_rule),
                f"{name}: allow rule must come after subagent deny-all",
            )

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
