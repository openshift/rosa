// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package status

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestStatus(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "status testing")
}

var _ = Describe("Discard", func() {
	It("ignores Progress events", func() {
		Expect(func() { Discard.Progress(ProgressEvent{Code: "x", Message: "hello"}) }).NotTo(Panic())
	})

	It("ignores Warn events", func() {
		Expect(func() { Discard.Warn(Warning{Code: "x", Message: "hello"}) }).NotTo(Panic())
	})
})

var _ = Describe("FuncObserver", func() {
	It("invokes OnProgress with the event", func() {
		var got ProgressEvent
		observer := FuncObserver{OnProgress: func(e ProgressEvent) { got = e }}

		observer.Progress(ProgressEvent{Code: "pkg.step", Message: "did the thing"})

		Expect(got).To(Equal(ProgressEvent{Code: "pkg.step", Message: "did the thing"}))
	})

	It("invokes OnWarn with the warning", func() {
		var got Warning
		observer := FuncObserver{OnWarn: func(w Warning) { got = w }}

		observer.Warn(Warning{Code: "pkg.caveat", Message: "heads up"})

		Expect(got).To(Equal(Warning{Code: "pkg.caveat", Message: "heads up"}))
	})

	It("treats a nil OnProgress as a no-op, like Discard", func() {
		observer := FuncObserver{}

		Expect(func() { observer.Progress(ProgressEvent{Message: "hello"}) }).NotTo(Panic())
	})

	It("treats a nil OnWarn as a no-op, like Discard", func() {
		observer := FuncObserver{}

		Expect(func() { observer.Warn(Warning{Message: "hello"}) }).NotTo(Panic())
	})

	It("satisfies Observer", func() {
		var _ Observer = FuncObserver{}
	})
})
