package apiv1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Bucket filters", func() {
	It("drops the filter when a normalized title covers different spellings", func() {
		field := bucketField{path: "title", gran: GranularityValue, kind: FieldTypeString, filter: "title"}
		var run bucketRun
		run.add(field, "cafe", "Café", 0, func() {})
		run.add(field, "cafe", "Cafe", 1, func() {})
		Expect(run.bucket.Count).To(Equal(2))
		Expect(run.bucket.Filter).To(BeNil())
	})

	It("keeps the public advisory filter for repeated explicit tracks", func() {
		field := bucketField{path: "explicitStatus", gran: GranularityValue, kind: FieldTypeString, filter: "explicitStatus"}
		var run bucketRun
		run.add(field, "e", "e", 0, func() {})
		run.add(field, "e", "e", 1, func() {})
		Expect(run.bucket.Filter).To(HaveValue(Equal("explicitStatus:explicit")))
	})

	It("escapes a title that begins with an operator so the filter selects only that title", func() {
		field := bucketField{path: "title", gran: GranularityValue, kind: FieldTypeString, filter: "title"}
		bucket := field.bucket("in:a,b", "in:A,B")
		Expect(bucket.Filter).To(HaveValue(Equal("title:eq:in:A,B")))
	})
})
