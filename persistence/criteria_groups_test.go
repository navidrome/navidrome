package persistence

import (
	"context"
	"database/sql"
	"regexp"
	"slices"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var trackStep = regexp.MustCompile(`\bmedia_file\b`)

var _ = Describe("Criteria grouping", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = asAdmin()
	})

	It("counts both editions under their normalized album name before pagination", func() {
		repo := newSQLStore(testDB()).Album()
		c := criteria.Criteria{Expression: criteria.Is{"id": []string{albumAbbeyRoad.ID, albumWithVersion.ID}}, Limit: 1, Offset: 1}
		g := criteria.Grouping{Field: criteria.GroupField{Name: "album"}, Mode: criteria.GroupCounts}
		rows := collectCursor(repo.GroupsByCriteria(ctx, c, g))
		Expect(rows).To(Equal([]criteria.GroupRow{{Key: "abbey road", Label: "Abbey Road", Count: 2}}))
	})

	DescribeTable("groups only the tracks that match the user's annotations of the track and its album", func(field criteria.GroupField, mode criteria.GroupMode, label string) {
		repo := newSQLStore(testDB()).MediaFile()
		for _, name := range []string{"loved", "other"} {
			tags := model.Tags{model.TagGenre: {name + " genre"}}
			Expect(newSQLStore(testDB()).Tag().Add(ctx, 1, tags.FlattenAll()...)).To(Succeed())
			Expect(repo.Put(ctx, &model.MediaFile{ID: name, LibraryID: 1, Path: name, Title: name, OrderTitle: name, Codec: name, Tags: tags})).To(Succeed())
			DeferCleanup(func() { _ = repo.Delete(ctx, name) })
		}
		Expect(repo.SetStar(ctx, true, "loved")).To(Succeed())

		c := criteria.Criteria{Sort: field.Name, Expression: criteria.All{
			criteria.Is{"loved": true}, criteria.Is{"albumloved": false}, criteria.Is{"id": []string{"loved", "other"}}}}
		rows := collectCursor(repo.GroupsByCriteria(ctx, c, criteria.Grouping{Field: field, Mode: mode}))
		Expect(rows).To(HaveExactElements(SatisfyAll(HaveField("Label", label), HaveField("Count", 1))))
	},
		Entry("genre facet", criteria.GroupField{Name: "genre", Multi: true}, criteria.GroupCounts, "loved genre"),
		Entry("codec facet", criteria.GroupField{Name: "codec"}, criteria.GroupCounts, "loved"),
		Entry("title letter index", criteria.GroupField{Name: "title", Granularity: "letter"}, criteria.GroupIndex, "L"),
	)

	DescribeTable("counts a field of the statistics index without reading the full tracks", func(name, granularity string, mode criteria.GroupMode, userCtx func() context.Context) {
		ctx, spy := userCtx(), analyzedSpy()
		g := criteria.Grouping{Field: criteria.GroupField{Name: name, Granularity: granularity, NullZero: name == "year"}, Mode: mode}
		collectCursor(newSQLStore(spy).MediaFile().GroupsByCriteria(ctx, criteria.Criteria{Sort: name}, g))
		Expect(trackSteps(spy)).To(HaveExactElements("SCAN media_file USING COVERING INDEX media_file_stats"))
	},
		Entry("codec facet, admin", "codec", "", criteria.GroupCounts, asAdmin),
		Entry("codec facet, user of one library", "codec", "", criteria.GroupCounts, asRestricted),
		Entry("year facet, admin", "year", "", criteria.GroupCounts, asAdmin),
		Entry("year facet, user of one library", "year", "", criteria.GroupCounts, asRestricted),
		Entry("decade facet, admin", "year", "decade", criteria.GroupCounts, asAdmin),
		Entry("decade facet, user of one library", "year", "decade", criteria.GroupCounts, asRestricted),
		Entry("year index, user of one library", "year", "", criteria.GroupIndex, asRestricted),
	)

	It("counts a field that the statistics index lacks from the field's own index", func() {
		spy := analyzedSpy()
		g := criteria.Grouping{Field: criteria.GroupField{Name: "channels"}}
		collectCursor(newSQLStore(spy).MediaFile().GroupsByCriteria(ctx, criteria.Criteria{}, g))
		Expect(trackSteps(spy)).To(ContainElement(ContainSubstring("USING COVERING INDEX media_file_channels")))
	})

	It("reads the tracks of a user's libraries in id order to count their genres", func() {
		ctx, spy := asRestricted(), analyzedSpy()
		g := criteria.Grouping{Field: criteria.GroupField{Name: "genre", Multi: true}}
		collectCursor(newSQLStore(spy).MediaFile().GroupsByCriteria(ctx, criteria.Criteria{}, g))
		Expect(trackSteps(spy)).To(ContainElement(ContainSubstring("USING COVERING INDEX media_file_id_missing")))
	})
})

// analyzedSpy gives SQLite the statistics of the test tracks until the spec ends. Without them, it may pick a good plan
// by luck. Write the fixtures first, because the spy holds the write lock.
func analyzedSpy() *querySpy {
	GinkgoHelper()
	ctx := context.WithoutCancel(GinkgoT().Context())
	tx, err := testDB().BeginTx(ctx, nil)
	Expect(err).ToNot(HaveOccurred())
	DeferCleanup(func() {
		Expect(tx.Rollback()).To(Succeed())
		_, err := testDB().ExecContext(ctx, "ANALYZE sqlite_schema")
		Expect(err).ToNot(HaveOccurred())
	})
	_, err = tx.ExecContext(ctx, "ANALYZE media_file")
	Expect(err).ToNot(HaveOccurred())
	return &querySpy{DBTX: tx}
}

// trackSteps returns the steps of the last query that read the media_file table.
func trackSteps(spy *querySpy) []string {
	GinkgoHelper()
	conn := spy.DBTX.(interface {
		Query(string, ...any) (*sql.Rows, error)
	})
	plan, err := queryPlan(conn, spy.last().query, spy.last().args...)
	Expect(err).ToNot(HaveOccurred())
	return slices.DeleteFunc(plan, func(step string) bool { return !trackStep.MatchString(step) })
}

func asAdmin() context.Context { return request.WithUser(GinkgoT().Context(), adminUser) }

func asRestricted() context.Context {
	ctx, _, user := restrictedFixture("stats")
	return request.WithUser(ctx, user)
}
