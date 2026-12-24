package fakeproc_test

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/navidrome/navidrome/tests/fakeproc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Install", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	It("writes the given stdout and stderr and exits with the given code", func() {
		exe := fakeproc.Install(GinkgoT(), fakeproc.Behavior{Stdout: "out", Stderr: "err", ExitCode: 3})

		out, err := exec.CommandContext(ctx, exe).Output()

		Expect(string(out)).To(Equal("out"))
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		Expect(ok).To(BeTrue(), "expected an ExitError, got %v", err)
		Expect(exitErr.ExitCode()).To(Equal(3))
		Expect(string(exitErr.Stderr)).To(Equal("err"))
	})

	It("echoes its arguments exactly as they were passed", func() {
		exe := fakeproc.Install(GinkgoT(), fakeproc.Behavior{EchoArgs: true})

		out, err := exec.CommandContext(ctx, exe, "--audio-device=auto", "/music/My Album/01 - Song.mp3").Output()

		Expect(err).ToNot(HaveOccurred())
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		Expect(lines).To(Equal([]string{exe, "--audio-device=auto", "/music/My Album/01 - Song.mp3"}))
	})

	It("sleeps before exiting", func() {
		exe := fakeproc.Install(GinkgoT(), fakeproc.Behavior{Sleep: 200 * time.Millisecond})

		start := time.Now()
		Expect(exec.CommandContext(ctx, exe).Run()).To(Succeed())
		Expect(time.Since(start)).To(BeNumerically(">=", 200*time.Millisecond))
	})
})
