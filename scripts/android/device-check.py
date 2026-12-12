"""Install and smoke-test a candidate APK on an explicitly selected device."""
import argparse
import re
import subprocess
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--serial", required=True)
    parser.add_argument("--apk", required=True, type=Path)
    parser.add_argument("--package", default="io.github.taosama.collie.dev")
    parser.add_argument("--expect-version")
    parser.add_argument("--screenshot", type=Path)
    args = parser.parse_args()
    if not args.apk.is_file():
        parser.error("--apk must be an existing file")
    if not re.fullmatch(r"[a-zA-Z0-9._]+", args.package):
        parser.error("--package must be an Android application ID")

    def adb(*command):
        return subprocess.check_output(
            ["adb", "-s", args.serial, *command], stderr=subprocess.STDOUT, timeout=90,
        )

    try:
        if adb("get-state").strip() != b"device":
            parser.exit(1, "adb device is not authorized or ready\n")
        if b"Success" not in adb("install", "-r", "-g", str(args.apk)):
            parser.exit(1, "APK installation failed\n")
        package = adb("shell", "dumpsys", "package", args.package).decode()
        if not re.search(r"(?m)^\s*versionName=\S+", package):
            parser.exit(1, f"{args.package} is not installed\n")
        if args.expect_version and not re.search(
            rf"(?m)^\s*versionName={re.escape(args.expect_version)}\s*$", package,
        ):
            parser.exit(1, f"{args.package} version does not match {args.expect_version}\n")
        component = f"{args.package}/io.github.taosama.collie.ui.MainActivity"
        adb("shell", "am", "force-stop", args.package)
        started = adb("shell", "am", "start", "-W", "-n", component).decode()
        if "Status: ok" not in started:
            parser.exit(1, started)
        activities = adb("shell", "dumpsys", "activity", "activities").decode()
        if not re.search(rf"(?:topResumedActivity|mResumedActivity)[^\n]*{re.escape(args.package)}/", activities):
            parser.exit(1, f"{args.package} is not in the foreground\n")
        if args.screenshot:
            screenshot = adb("exec-out", "screencap", "-p")
            if not screenshot.startswith(b"\x89PNG\r\n\x1a\n"):
                parser.exit(1, "adb did not return a PNG screenshot\n")
            args.screenshot.write_bytes(screenshot)
        print(f"Installed and launched {args.package} on {args.serial}")
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as err:
        parser.exit(1, (err.output or b"").decode(errors="replace") + f"\n{err}\n")


if __name__ == "__main__":
    main()
