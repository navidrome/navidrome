package apiv1

import (
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/id"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("filters", func() {
	var f entityFields

	BeforeEach(func() {
		var err error
		f, err = newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
	})

	DescribeTable("parseFilters reads the operator only when a known one comes before a second colon",
		func(filter string, want criteria.Expression) {
			all, err := f.parseFilters([]string{filter})
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(Equal(criteria.All{criteria.Any{want}}))
		},
		Entry("colons after the operator stay in the value", "title:eq:a:b", criteria.Is{"title": "a:b"}),
		Entry("an unknown operator is part of an eq value", "title:Live:at Wembley", criteria.Is{"title": "Live:at Wembley"}),
		Entry("an operator name alone is a value", "title:in", criteria.Is{"title": "in"}),
		Entry("a value that starts with an operator", "title:eq:in:x", criteria.Is{"title": "in:x"}),
		Entry("a list", "title:in:x,y", criteria.Is{"title": []any{"x", "y"}}),
		Entry("a list item with an escaped comma", `title:in:a\,b,c`, criteria.Is{"title": []any{"a,b", "c"}}),
		Entry("a list item with an escaped backslash", `title:notIn:a\\,b`, criteria.IsNot{"title": []any{`a\`, "b"}}),
		Entry("an eq value keeps commas and backslashes", `title:a\,b, c`, criteria.Is{"title": `a\,b, c`}),
		Entry("a tag", "tags.mood:x", criteria.Is{"mood_id": id.NewTagID("mood", "x")}),
	)

	DescribeTable("parseFilters matches tag and genre names by their stored ids, which ignore case",
		func(filter string, want criteria.Expression) {
			all, err := f.parseFilters([]string{filter})
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(Equal(criteria.All{criteria.Any{want}}))
		},
		Entry("eq on a tag", "tags.mood:Calm", criteria.Is{"mood_id": id.NewTagID("mood", "calm")}),
		Entry("the .name of a tag", "tags.mood.name:ne:CALM", criteria.IsNot{"mood_id": id.NewTagID("mood", "calm")}),
		Entry("a list of tag values", "tags.mood:in:Calm,dark", criteria.Is{"mood_id": []any{id.NewTagID("mood", "calm"), id.NewTagID("mood", "dark")}}),
		Entry("a tag id as given", "tags.mood.id:notIn:a1,b2", criteria.IsNot{"mood_id": []any{"a1", "b2"}}),
		Entry("a genre name", "genres.name:ROCK", criteria.Is{"genre_id": id.NewTagID("genre", "rock")}),
		Entry("the id of genre as a tag", "tags.genre.id:a1", criteria.Is{"genre_id": "a1"}),
		Entry("text matching keeps the value", "tags.mood:contains:Cal", criteria.Contains{"mood": "Cal"}),
	)

	It("matches a tag's values when another tag already owns its id field name", func() {
		criteria.AddTagNames([]string{"filterclash_id", "filterclash"})
		all, err := f.parseFilters([]string{"tags.filterclash:Calm"})
		Expect(err).ToNot(HaveOccurred())
		Expect(all).To(Equal(criteria.All{criteria.Any{criteria.Is{"filterclash": "Calm"}}}))
	})

	It("rejects operators a tag id does not allow", func() {
		_, err := f.parseFilters([]string{"tags.mood.id:contains:a"})
		Expect(err).To(HaveOccurred())
	})

	It("groups filters on the same field, in the order fields first appear", func() {
		all, err := f.parseFilters([]string{"duration:1", "title:a", "duration:2"})
		Expect(err).ToNot(HaveOccurred())
		Expect(all).To(Equal(criteria.All{
			criteria.Any{criteria.Is{"duration": 1.0}, criteria.Is{"duration": 2.0}},
			criteria.Any{criteria.Is{"title": "a"}},
		}))
	})

	It("fails at startup when the spec has an operator with no criteria expression", func() {
		doc := loadSpec()
		op := doc.Components.Schemas["FilterOperator"].Value
		op.Enum = append(op.Enum, "within")
		Expect(checkOperators(doc)).To(MatchError(ContainSubstring("within")))
	})
})
