# OpenDive

## Before starting any task

- Check the current branch, workflow files, toolchain pins and dependency manifests before making changes. Check the latest stable releases from official sources each time. Include any tools or dependencies introduced by the task.
- For Windows CI, compare Go and Python with [Go downloads](https://go.dev/dl/) and [Python downloads](https://www.python.org/downloads/). Confirm Windows x64 availability. The Go version in `go.mod` specifies the minimum supported language version.
- For each GitHub Action, check its upstream releases and read `action.yml` at the release commit. Verify the runtime is supported by the runner and check breaking changes to inputs and outputs. Keep full commit pins and their version comments in sync.
- Use the latest compatible stable versions. Report any version that could not be verified or upgraded and explain the reason. Keep the build instructions current when changing the toolchain.
- After a workflow change, inspect the Windows run for failures and deprecation warnings, including post-job logs. Verify tests, packaging and artifact upload.
