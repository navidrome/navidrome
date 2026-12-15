package playback

import (
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Queues", func() {
	var queue *Queue

	BeforeEach(func() {
		queue = NewQueue()
		queue.Add(model.MediaFiles{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}, {ID: "5"}})
	})

	It("could read data by ID", func() {
		idx, err := queue.getMediaFileIndexByID("5")
		Expect(err).ToNot(HaveOccurred())
		Expect(idx).To(Equal(4))

		queue.SetIndex(idx)
		Expect(queue.Current().ID).To(Equal("5"))
	})

	It("keeps the current track when shuffling", func() {
		queue.SetIndex(2)
		queue.Shuffle()
		Expect(queue.Current().ID).To(Equal("3"))
		Expect(queue.Size()).To(Equal(5))
	})

	It("keeps the current track when removing others, and drops it when it is removed", func() {
		queue.SetIndex(2)
		queue.Remove(0)
		Expect(queue.Size()).To(Equal(4))
		Expect(queue.Current().ID).To(Equal("3"))

		queue.Remove(1)
		Expect(queue.Current()).To(BeNil())
	})
})
