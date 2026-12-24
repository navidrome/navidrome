package events

import (
	"context"

	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Broker", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	DescribeTable("shouldSend",
		func(senderClientID, senderUsername string, expected bool) {
			c := client{clientUniqueId: "1111", username: "janedoe"}
			if senderClientID != "" {
				ctx = request.WithClientUniqueId(ctx, senderClientID)
			}
			ctx = request.WithUsername(ctx, senderUsername)
			var b broker
			Expect(b.shouldSend(message{senderCtx: ctx}, c)).To(Equal(expected))
		},
		Entry("same username, different clientUniqueId", "2222", "janedoe", true),
		Entry("same username, same clientUniqueId", "1111", "janedoe", false),
		Entry("different username, with clientUniqueId", "3333", "johndoe", false),
		Entry("same username, no clientUniqueId", "", "janedoe", true),
		Entry("different username, no clientUniqueId", "", "johndoe", true),
	)

	DescribeTable("shouldSend an event marked for admins",
		func(isAdmin bool, expected bool) {
			c := client{username: "janedoe", isAdmin: isAdmin}
			var b broker
			Expect(b.shouldSend(message{senderCtx: broadcastToAll(ToAdmins(ctx))}, c)).To(Equal(expected))
		},
		Entry("to an admin", true, true),
		Entry("not to a regular user", false, false),
	)
})
