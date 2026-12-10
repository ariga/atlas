// Copyright 2021-present The Atlas Authors. All rights reserved.
// This source code is licensed under the Apache 2.0 license found
// in the LICENSE file in the root directory of this source tree.

//go:build unix

package atlasexec

import (
	"os/exec"
	"syscall"
)

// setCancel asks a cancelled command to stop with SIGTERM, which reaches only
// the process it started. The CLI handles it by cleaning up before it exits,
// where the SIGKILL of exec.CommandContext leaves it no time to. Nothing kills
// a child that does not stop: the command waits for it to exit.
func setCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}
