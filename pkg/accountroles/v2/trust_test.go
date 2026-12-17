// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"encoding/json"
	"net/url"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Installer trust merging", func() {
	It("leaves existing explicit account-ID trust unchanged", func() {
		policy := trustFor(testJumpARN, testAccountID)
		actual, changed, err := mergeTrust(policy, testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeFalse())
		Expect(actual).To(Equal(policy))
	})

	It("accepts URL-encoded, singleton-statement and array-value documents", func() {
		policy := `{"Version":"2012-10-17","Statement":{"Effect":"Allow","Action":["sts:AssumeRole"],"Principal":{"AWS":["` + testJumpARN + `"]},"Condition":{"StringEquals":{"sts:ExternalId":["` + testAccountID + `"]}}}}`
		_, changed, err := mergeTrust(url.QueryEscape(policy), testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeFalse())
		Expect(sameTrust(trustFor(testJumpARN, testAccountID), policy)).To(BeTrue())
	})

	It("preserves another environment's statement, conditions and explicit deny", func() {
		policy := `{"Version":"2012-10-17","Statement":[
   {"Sid":"Other","Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":"` + otherJumpARN + `"},"Condition":{"StringEquals":{"sts:ExternalId":"other-id"},"Bool":{"aws:MultiFactorAuthPresent":"true"}}},
   {"Sid":"Deny","Effect":"Deny","NotPrincipal":{"AWS":"` + otherJumpARN + `"},"Action":"sts:AssumeRole"}
  ]}`
		_, original, err := parseTrust(policy)
		Expect(err).NotTo(HaveOccurred())
		merged, changed, err := mergeTrust(policy, testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())
		_, statements, err := parseTrust(merged)
		Expect(err).NotTo(HaveOccurred())
		Expect(statements).To(HaveLen(3))
		Expect(statements[:2]).To(Equal(original))
	})

	It("separates a grouped principal before strengthening its conditions", func() {
		policy := `{"Version":"2012-10-17","Statement":[{"Sid":"Shared","Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":["` + testJumpARN + `","` + otherJumpARN + `"]},"Condition":{"Bool":{"aws:MultiFactorAuthPresent":"true"}}}]}`
		merged, changed, err := mergeTrust(policy, testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())
		_, statements, err := parseTrust(merged)
		Expect(err).NotTo(HaveOccurred())
		Expect(statements).To(HaveLen(2))
		other, _ := json.Marshal(statements[0])
		Expect(other).To(MatchJSON(`{"Sid":"Shared","Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":["` + otherJumpARN + `"]},"Condition":{"Bool":{"aws:MultiFactorAuthPresent":"true"}}}`))
		current, _ := json.Marshal(statements[1])
		Expect(string(current)).To(ContainSubstring(testAccountID))
		Expect(string(current)).To(ContainSubstring("aws:MultiFactorAuthPresent"))
		Expect(statements[1]).NotTo(HaveKey("Sid"))
		_, changed, err = mergeTrust(merged, testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeFalse())
	})

	It("recognizes case-insensitive IAM actions when adding required conditions", func() {
		policy := `{"Statement":{"Effect":"Allow","Action":"sts:assumerole","Principal":{"AWS":"` + testJumpARN + `"}}}`
		merged, changed, err := mergeTrust(policy, testJumpARN, testAccountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())
		_, statements, err := parseTrust(merged)
		Expect(err).NotTo(HaveOccurred())
		Expect(statements).To(HaveLen(1))
		Expect(merged).To(ContainSubstring("sts:ExternalId"))
	})

	DescribeTable("rejects incompatible or ambiguous trust", func(policy string) {
		_, _, err := mergeTrust(policy, testJumpARN, testAccountID)
		Expect(err).To(HaveOccurred())
	},
		Entry("wrong ExternalId", trustFor(testJumpARN, "wrong")),
		Entry("optional ExternalId", strings.ReplaceAll(trustFor(testJumpARN, testAccountID), "StringEquals", "StringEqualsIfExists")),
		Entry("wildcard ExternalId", strings.ReplaceAll(trustFor(testJumpARN, testAccountID), testAccountID, "*")),
		Entry("wildcard principal", `{"Statement":{"Effect":"Allow","Action":"sts:AssumeRole","Principal":"*"}}`),
		Entry("account-wide principal", `{"Statement":{"Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":"arn:aws:iam::210987654321:root"}}}`),
		Entry("wildcard action", `{"Statement":{"Effect":"Allow","Action":"sts:*","Principal":{"AWS":"`+testJumpARN+`"}}}`),
		Entry("NotPrincipal", `{"Statement":{"Effect":"Allow","Action":"sts:AssumeRole","NotPrincipal":{"AWS":"`+otherJumpARN+`"}}}`),
		Entry("broken JSON", "broken"),
		Entry("missing statements", `{}`),
		Entry("null document", `null`),
		Entry("empty statements", `{"Statement":[]}`),
		Entry("unknown effect", `{"Statement":{"Effect":"Unknown"}}`),
		Entry("invalid encoded policy", "%invalid"),
		Entry("ambiguous condition", `{"Statement":{"Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":"`+testJumpARN+`"},"Condition":"unknown"}}`),
	)
})
