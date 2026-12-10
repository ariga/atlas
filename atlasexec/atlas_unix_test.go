// Copyright 2021-present The Atlas Authors. All rights reserved.
// This source code is licensed under the Apache 2.0 license found
// in the LICENSE file in the root directory of this source tree.

//go:build unix

package atlasexec_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ariga.io/atlas/atlasexec"
	"github.com/stretchr/testify/require"
)

// A cancelled command gets SIGTERM and is never killed:
// a CLI that runs on after it is waited for.
func TestCancel_SIGTERM(t *testing.T) {
	var (
		apply = func(ctx context.Context, c *atlasexec.Client) error {
			_, err := c.MigrateApplySlice(ctx, &atlasexec.MigrateApplyParams{})
			return err
		}
		stream = func(ctx context.Context, c *atlasexec.Client) error {
			s, err := c.CopilotStream(ctx, &atlasexec.CopilotParams{Prompt: "p"})
			if err != nil {
				return err
			}
			for s.Next() {
			}
			return s.Err()
		}
		stops = `sleep 30 >/dev/null & p=$!
trap 'echo TERM; kill $p; exit 1' TERM
touch READY
wait
`
	)
	for _, tt := range []struct {
		name   string
		script string
		run    func(context.Context, *atlasexec.Client) error
		err    string
	}{
		{
			name:   "stops",
			script: stops,
			run:    apply,
			err:    "TERM",
		},
		{
			name:   "stream stops",
			script: stops,
			run:    stream,
			err:    "TERM",
		},
		{
			name: "runs on",
			script: `trap 'echo TERM' TERM
touch READY
i=0
while [ $i -lt 10 ]; do i=$((i+1)); sleep 0.1 >/dev/null; done
echo done
`,
			run: apply,
			err: "TERM\ndone",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, ready := fakeCLI(t, tt.script)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var (
				err  error
				done = make(chan struct{})
			)
			go func() {
				defer close(done)
				err = tt.run(ctx, c)
			}()
			ready()
			cancel()
			<-done
			require.EqualError(t, err, tt.err)
		})
	}
}

// fakeCLI returns a client running script as its atlas binary, in a directory
// of its own, and a function that waits for the script to create READY there.
// The script's stderr is dropped, so its stdout is the error a run returns.
func fakeCLI(t *testing.T, script string) (*atlasexec.Client, func()) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "atlas")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexec 2>/dev/null\n"+script), 0o700))
	c, err := atlasexec.NewClient(dir, bin)
	require.NoError(t, err)
	return c, func() {
		require.Eventually(t, func() bool {
			_, err := os.Stat(filepath.Join(dir, "READY"))
			return err == nil
		}, 10*time.Second, 10*time.Millisecond)
	}
}
