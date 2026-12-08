// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package reporter

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/pkg/status"
)

// recordingLogger is a Logger test double that records the rendered text
// passed to Infof/Warnf, without printing anywhere.
type recordingLogger struct {
	infoMessages []string
	warnMessages []string
}

func (l *recordingLogger) Debugf(string, ...any) {}

func (l *recordingLogger) Errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

func (l *recordingLogger) Infof(format string, args ...any) {
	l.infoMessages = append(l.infoMessages, fmt.Sprintf(format, args...))
}

func (l *recordingLogger) IsTerminal() bool { return false }

func (l *recordingLogger) Warnf(format string, args ...any) {
	l.warnMessages = append(l.warnMessages, fmt.Sprintf(format, args...))
}

var _ = Describe("NewObserver", func() {
	var (
		logger   *recordingLogger
		observer status.Observer
	)

	BeforeEach(func() {
		logger = &recordingLogger{}
		observer = NewObserver(logger)
	})

	It("renders a Progress event through Infof", func() {
		observer.Progress(status.ProgressEvent{Code: "pkg.step", Message: "did the thing"})

		Expect(logger.infoMessages).To(ConsistOf("did the thing"))
		Expect(logger.warnMessages).To(BeEmpty())
	})

	It("renders a Warn event through Warnf", func() {
		observer.Warn(status.Warning{Code: "pkg.caveat", Message: "heads up"})

		Expect(logger.warnMessages).To(ConsistOf("heads up"))
		Expect(logger.infoMessages).To(BeEmpty())
	})

	It("treats Message as a literal, not a format string", func() {
		observer.Progress(status.ProgressEvent{Message: "progress at 50%d mark"})
		observer.Warn(status.Warning{Message: "heads up: 50%s done"})

		Expect(logger.infoMessages).To(ConsistOf("progress at 50%d mark"))
		Expect(logger.warnMessages).To(ConsistOf("heads up: 50%s done"))
	})
})
