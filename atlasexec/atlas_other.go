// Copyright 2021-present The Atlas Authors. All rights reserved.
// This source code is licensed under the Apache 2.0 license found
// in the LICENSE file in the root directory of this source tree.

//go:build !unix

package atlasexec

import "os/exec"

// setCancel keeps the kill of exec.CommandContext: there is no SIGTERM to send.
func setCancel(*exec.Cmd) {}
