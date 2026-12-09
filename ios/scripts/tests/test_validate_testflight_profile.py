import contextlib
import importlib.util
import io
import plistlib
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "validate-testflight-profile.py"
SPEC = importlib.util.spec_from_file_location("validate_testflight_profile", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class ProfileValidationTests(unittest.TestCase):
    def setUp(self):
        self.temporary_directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary_directory.cleanup)
        self.profile_path = Path(self.temporary_directory.name) / "profile.plist"
        self.profile = {
            "UUID": "123e4567-e89b-12d3-a456-426614174000",
            "Name": "Example App Store",
            "TeamIdentifier": ["TEAMID1234"],
            "ExpirationDate": datetime.now(timezone.utc) + timedelta(days=30),
            "Entitlements": {
                "application-identifier": "TEAMID1234.example.app",
                "get-task-allow": False,
                "beta-reports-active": True,
                "aps-environment": "production",
                "com.apple.security.application-groups": ["group.example.app"],
                "keychain-access-groups": ["TEAMID1234.example.app"],
            },
        }

    def write_profile(self):
        with self.profile_path.open("wb") as handle:
            plistlib.dump(self.profile, handle)

    def validate(self, require_push=True):
        return MODULE.validate_profile(
            self.profile_path, "example.app", "TEAMID1234", "group.example.app", require_push
        )

    def assert_invalid(self, message):
        self.write_profile()
        with contextlib.redirect_stderr(io.StringIO()) as stderr:
            with self.assertRaises(SystemExit) as raised:
                self.validate()
        self.assertEqual(raised.exception.code, 1)
        self.assertIn(message, stderr.getvalue())

    def test_valid_app_profile(self):
        self.write_profile()
        self.assertEqual(
            self.validate(),
            ("123e4567-e89b-12d3-a456-426614174000", "Example App Store"),
        )

    def test_widget_profile_does_not_require_push(self):
        del self.profile["Entitlements"]["aps-environment"]
        self.write_profile()
        self.assertEqual(self.validate(require_push=False)[1], "Example App Store")

    def test_expired_profile_fails(self):
        self.profile["ExpirationDate"] = datetime.now(timezone.utc) - timedelta(seconds=1)
        self.assert_invalid("expired")

    def test_debug_entitlement_fails(self):
        self.profile["Entitlements"]["get-task-allow"] = True
        self.assert_invalid("get-task-allow")

    def test_missing_app_group_fails(self):
        self.profile["Entitlements"]["com.apple.security.application-groups"] = []
        self.assert_invalid("missing app group")

    def test_missing_keychain_group_fails(self):
        self.profile["Entitlements"]["keychain-access-groups"] = []
        self.assert_invalid("missing keychain group")

    def test_team_wildcard_keychain_group_passes(self):
        self.profile["Entitlements"]["keychain-access-groups"] = [
            "TEAMID1234.*",
            "com.apple.token",
        ]
        self.write_profile()
        self.assertEqual(
            self.validate(),
            ("123e4567-e89b-12d3-a456-426614174000", "Example App Store"),
        )

    def test_foreign_or_bare_wildcard_keychain_group_fails(self):
        self.profile["Entitlements"]["keychain-access-groups"] = ["OTHERTEAM.*", "*"]
        self.assert_invalid("missing keychain group")

    def test_widget_bundle_mismatch_fails(self):
        self.profile["Entitlements"]["application-identifier"] = "TEAMID1234.example.app.widgets"
        self.assert_invalid("application-identifier")


if __name__ == "__main__":
    unittest.main()
