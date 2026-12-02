"""Unit tests for the build-input validators."""

from pathlib import Path
import sys
import tempfile
import unittest


sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import validate_build_inputs as validators  # noqa: E402


class ValidatorTestCase(unittest.TestCase):
    def setUp(self):
        self._tempdir = tempfile.TemporaryDirectory()
        self.root = Path(self._tempdir.name)
        self.addCleanup(self._tempdir.cleanup)

    def write(self, relative_path: str, content: str) -> Path:
        path = self.root / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        return path


class GoModulesTest(ValidatorTestCase):
    def test_version_qualified_replace_only_applies_to_matching_version(self):
        self.write(
            "go.mod",
            """module example.com/root

go 1.24

require example.com/lib v1.2.0

replace example.com/lib v1.2.0 => ./lib
""",
        )
        (self.root / "lib").mkdir()

        result = validators.check_go_modules(self.root)

        self.assertEqual(result.errors, [])

    def test_version_qualified_replace_does_not_hide_other_version(self):
        self.write(
            "go.mod",
            """module example.com/root

go 1.24

require example.com/lib v1.3.0

replace example.com/lib v1.2.0 => ./lib
""",
        )
        (self.root / "lib").mkdir()

        result = validators.check_go_modules(self.root)

        self.assertIn(
            "external requirements but go.sum is missing", "\n".join(result.errors)
        )

    def test_remote_replace_checks_replacement_module_sum(self):
        self.write(
            "go.mod",
            """module example.com/root

go 1.24

require example.com/lib v1.2.0

replace example.com/lib => example.com/fork v1.0.0
""",
        )
        self.write("go.sum", "example.com/fork v1.0.0 h1:abc\n")

        result = validators.check_go_modules(self.root)

        self.assertEqual(result.errors, [])
        self.assertEqual(result.warnings, [])

    def test_local_replace_target_outside_repository_fails(self):
        outside = self.root.parent / f"{self.root.name}-outside-build-inputs"
        self.write(
            "go.mod",
            """module example.com/root

go 1.24

replace example.com/lib => ../outside-build-inputs
""",
        )
        self.addCleanup(outside.rmdir)
        outside.mkdir()

        result = validators.check_go_modules(self.root)

        self.assertIn("escapes the repository", "\n".join(result.errors))

    def test_missing_local_replace_target_fails(self):
        self.write(
            "go.mod",
            """module example.com/root

go 1.24

replace example.com/lib => ./missing
""",
        )

        result = validators.check_go_modules(self.root)

        self.assertIn("does not exist", "\n".join(result.errors))


class PythonRequirementsTest(ValidatorTestCase):
    def write_requirements(self, content: str, lock: str | None = None) -> None:
        self.write("jobs/async-upload/requirements.txt", content)
        if lock is not None:
            self.write("jobs/async-upload/poetry.lock", lock)

    def test_pinned_requirements_must_match_lock(self):
        self.write_requirements(
            "Requests==2.32.0\n",
            '[[package]]\nname = "requests"\nversion = "2.32.0"\n',
        )

        result = validators.check_python_requirements(self.root)

        self.assertEqual(result.errors, [])
        self.assertEqual(result.checked, 1)

    def test_unpinned_requirement_fails(self):
        self.write_requirements(
            "requests>=2.32.0\n",
            '[[package]]\nname = "requests"\nversion = "2.32.0"\n',
        )

        result = validators.check_python_requirements(self.root)

        self.assertIn("not exactly pinned", "\n".join(result.errors))

    def test_direct_reference_fails(self):
        self.write_requirements(
            "requests @ https://example.com/requests.whl\n",
            '[[package]]\nname = "requests"\nversion = "2.32.0"\n',
        )

        result = validators.check_python_requirements(self.root)

        self.assertIn("not hermetic", "\n".join(result.errors))

    def test_lock_version_mismatch_fails(self):
        self.write_requirements(
            "requests==2.32.0\n",
            '[[package]]\nname = "requests"\nversion = "2.31.0"\n',
        )

        result = validators.check_python_requirements(self.root)

        self.assertIn("does not match poetry.lock", "\n".join(result.errors))


class DockerfileCopiesTest(ValidatorTestCase):
    def write_inputs(self, go_mod: str, dockerfile: str) -> None:
        self.write("go.mod", go_mod)
        self.write("Dockerfile", dockerfile)

    def test_copy_directory_covers_local_replace(self):
        self.write_inputs(
            """module example.com/root

replace example.com/lib => ./lib
""",
            "COPY [\"lib/\", \"lib/\"]\n",
        )

        result = validators.check_dockerfile_copies(self.root)

        self.assertEqual(result.errors, [])

    def test_missing_copy_fails(self):
        self.write_inputs(
            """module example.com/root

replace example.com/lib => ./lib
""",
            "COPY [\"go.mod\", \"./\"]\n",
        )

        result = validators.check_dockerfile_copies(self.root)

        self.assertIn("does not COPY local replace target lib", "\n".join(result.errors))

    def test_wildcard_copy_covers_nested_target(self):
        self.write_inputs(
            """module example.com/root

replace example.com/lib => ./packages/lib
""",
            "COPY packages/* packages/\n",
        )

        result = validators.check_dockerfile_copies(self.root)

        self.assertEqual(result.errors, [])


if __name__ == "__main__":
    unittest.main()
