package scheduler

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/robfig/cron/v3"
)

var _ = Describe("ParseCrontab", func() {
	It("accepts a 6-field expression with seconds", func() {
		sched, err := ParseCrontab("30 5 * * * *")
		Expect(err).ToNot(HaveOccurred())
		Expect(sched).To(BeAssignableToTypeOf(&cron.SpecSchedule{}))
	})

	It("converts duration string to @every", func() {
		sched, err := ParseCrontab("5m")
		Expect(err).ToNot(HaveOccurred())
		Expect(sched).To(BeAssignableToTypeOf(cron.ConstantDelaySchedule{}))
	})

	It("returns error for empty string", func() {
		_, err := ParseCrontab("")
		Expect(err).To(HaveOccurred())
	})

	Describe("random ~ syntax", func() {
		DescribeTable("resolves to a value within the field bounds",
			func(spec string, field func(*cron.SpecSchedule) uint64, minV, maxV int) {
				sched, err := ParseCrontab(spec)
				Expect(err).ToNot(HaveOccurred())
				v := findSetBit(field(sched.(*cron.SpecSchedule)))
				Expect(v).To(BeNumerically(">=", minV))
				Expect(v).To(BeNumerically("<=", maxV))
			},
			Entry("A~B", "0~30 * * * *", minuteField, 0, 30),
			Entry("~ alone", "~ * * * *", minuteField, 0, 59),
			Entry("~B as min~B", "~15 * * * *", minuteField, 0, 15),
			Entry("A~ as A~max", "15~ * * * *", minuteField, 15, 59),
			Entry("~ in DOM", "0 0 ~ * *", func(s *cron.SpecSchedule) uint64 { return s.Dom }, 1, 31),
			Entry("~ in month", "0 0 1 ~ *", func(s *cron.SpecSchedule) uint64 { return s.Month }, 1, 12),
			Entry("~ in DOW", "0 0 * * ~", func(s *cron.SpecSchedule) uint64 { return s.Dow }, 0, 6),
		)

		It("resolves multiple random fields independently", func() {
			sched, err := ParseCrontab("0~30 0~12 * * *")
			Expect(err).ToNot(HaveOccurred())
			spec := sched.(*cron.SpecSchedule)
			Expect(findSetBit(spec.Minute)).To(BeNumerically("<=", 30))
			Expect(findSetBit(spec.Hour)).To(BeNumerically("<=", 12))
		})

		It("preserves TZ= prefix through resolution", func() {
			sched, err := ParseCrontab("TZ=America/New_York 0~30 * * * *")
			Expect(err).ToNot(HaveOccurred())
			spec := sched.(*cron.SpecSchedule)
			nyc, _ := time.LoadLocation("America/New_York")
			Expect(spec.Location).To(Equal(nyc))
		})

		It("preserves non-random fields", func() {
			sched, err := ParseCrontab("0~30 10 * * *")
			Expect(err).ToNot(HaveOccurred())
			spec := sched.(*cron.SpecSchedule)
			Expect(spec.Hour & (1 << 10)).ToNot(BeZero())
		})
	})

	DescribeTable("rejects invalid expressions",
		func(spec, msg string) {
			_, err := ParseCrontab(spec)
			Expect(err).To(MatchError(ContainSubstring(msg)))
		},
		Entry("min > max", "30~0 * * * *", "beyond end"),
		Entry("value above field maximum", "0~60 * * * *", "above maximum"),
		Entry("value below field minimum", "0 0 0~15 * *", "below minimum"),
		Entry("~ mixed with comma (list)", "0~30,45 * * * *", "cannot be combined"),
		Entry("~ mixed with slash (step)", "0~30/5 * * * *", "cannot be combined"),
		Entry("@ descriptor with ~", "@every 0~30m", "descriptor"),
		Entry("wrong number of fields", "0~30 * *", ""),
		Entry("non-numeric range values", "a~b * * * *", ""),
	)
})

func minuteField(s *cron.SpecSchedule) uint64 { return s.Minute }

// findSetBit returns the lowest bit position set in v, ignoring the starBit (bit 63).
func findSetBit(v uint64) int {
	v &^= 1 << 63 // clear starBit
	for i := range 63 {
		if v&(1<<uint(i)) != 0 {
			return i
		}
	}
	return -1
}
