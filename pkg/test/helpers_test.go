// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package test

import (
	"fmt"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Test helpers", func() {
	Context("StdOutReader", func() {
		var stringToPrint = "Testing\nTesting\n\t123"
		var stringToPrint2 = "testing out recording and reading stdout, which should allow us to easily test actual " +
			"output printed to the terminal it's nice to have, and eases testing by not only focusing on function " +
			"returns, but also functions which do not return anything\t\t\t123"
		It("Record and read stdout", func() {
			t := NewTestRuntime()
			err := t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			fmt.Println(stringToPrint)
			out, err := t.StdOutReader.Read()
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(Equal(stringToPrint + "\n"))

			err = t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			fmt.Println(stringToPrint2)
			out, err = t.StdOutReader.Read()
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(Equal(stringToPrint2 + "\n"))

			// Make sure it does not continue to capture
			fmt.Println("!!!!!")
			_, err = t.StdOutReader.Read()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(Equal("close |1: file already closed"))
		})

		It("Restores stdout when Read is never called", func() {
			originalStdOut := os.Stdout
			t := NewTestRuntime()

			err := t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			Expect(os.Stdout).ToNot(BeIdenticalTo(originalStdOut))

			// This is what the cleanup registered by Record runs at the end of a spec.
			t.StdOutReader.stopRecording()
			Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))

			// Releasing an already released capture must not touch stdout again.
			t.StdOutReader.stopRecording()
			Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))
		})

		It("Does not touch stdout when the capture was already read", func() {
			originalStdOut := os.Stdout
			t := NewTestRuntime()

			err := t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			fmt.Println(stringToPrint)
			out, err := t.StdOutReader.Read()
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(Equal(stringToPrint + "\n"))
			Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))

			t.StdOutReader.stopRecording()
			Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))
		})

		It("Restores the real stdout when a capture is never read before the next one", func() {
			originalStdOut := os.Stdout
			t := NewTestRuntime()

			err := t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			fmt.Println("this output is captured and never read")

			// The second Record must release the first capture, otherwise it would save the
			// first pipe's writer as the stdout to go back to.
			err = t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			fmt.Println(stringToPrint)

			out, err := t.StdOutReader.Read()
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(Equal(stringToPrint + "\n"))
			Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))
		})

		It("Restores stdout through the cleanup Record registers", func() {
			originalStdOut := os.Stdout
			// Registered before Record, so Ginkgo runs it after the cleanup Record registers and
			// it observes the state that cleanup leaves behind. Without that cleanup, os.Stdout
			// would still point at this spec's pipe.
			DeferCleanup(func() {
				Expect(os.Stdout).To(BeIdenticalTo(originalStdOut))
			})

			t := NewTestRuntime()
			err := t.StdOutReader.Record()
			Expect(err).ToNot(HaveOccurred())
			Expect(os.Stdout).ToNot(BeIdenticalTo(originalStdOut))
			fmt.Println("this output is captured and never read")
		})
	})
})
