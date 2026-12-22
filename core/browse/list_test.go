package browse_test

import (
	"context"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type trackQueries struct {
	model.MediaFileRepository
	counts, positions int
	beforeLoad        func()
}

func (r *trackQueries) GetAllByCriteria(ctx context.Context, c criteria.Criteria) (model.MediaFiles, error) {
	if r.beforeLoad != nil {
		r.beforeLoad()
	}
	return r.MediaFileRepository.GetAllByCriteria(ctx, c)
}

func (r *trackQueries) CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error) {
	r.counts++
	return r.MediaFileRepository.CountByCriteria(ctx, c)
}

func (r *trackQueries) PositionsByCriteria(ctx context.Context, c criteria.Criteria, fields []criteria.GroupField) (criteria.Positions, error) {
	r.positions++
	return r.MediaFileRepository.PositionsByCriteria(ctx, c, fields)
}

var _ = Describe("List", func() {
	var ctx context.Context
	var repo *trackQueries
	var req browse.Request
	id := func(m model.MediaFile) string { return m.ID }

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "admin", IsAdmin: true})
		ds := persistence.New(db.Db())
		persistencetest.PutMediaFiles(ctx, ds,
			model.MediaFile{ID: "a", Title: "Ash", OrderTitle: "ash", Year: 1990, Tags: model.Tags{"genre": {"Rock"}}},
			model.MediaFile{ID: "b", Title: "Blue", OrderTitle: "blue", Year: 1990, Tags: model.Tags{"genre": {"Jazz", "Rock"}}},
			model.MediaFile{ID: "c", Title: "Birch", OrderTitle: "birch", Year: 1995, Tags: model.Tags{"genre": {"Rock"}}})
		repo = &trackQueries{MediaFileRepository: ds.MediaFile()}
		req = browse.Request{Criteria: criteria.Criteria{Sort: "title", Limit: 1}, WantTotal: true}
	})

	It("uses a complete letter index for page boundaries and total without a position or count query", func() {
		letter := browse.Field{Column: criteria.GroupField{Name: "title", Granularity: "letter"}}
		req.Sections, req.Index = []browse.Field{letter}, &letter
		req.Criteria.Offset = 2
		items, page, err := browse.List(ctx, repo, req, id)
		Expect(err).NotTo(HaveOccurred())
		Expect(items).To(HaveExactElements(HaveField("ID", "b")))
		Expect(page.Sections).To(HaveExactElements(SatisfyAll(HaveField("Key", "B"), HaveField("Count", 2), HaveField("Offset", HaveValue(Equal(1))))))
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(repo.positions).To(BeZero())
		Expect(repo.counts).To(BeZero())
	})

	It("uses the statistics count for a full page", func() {
		req.Stats = []criteria.StatField{{Name: "year"}}
		_, page, err := browse.List(ctx, repo, req, id)
		Expect(err).NotTo(HaveOccurred())
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(repo.counts).To(BeZero())
	})

	It("recomputes section offsets if a track disappears between the position and item reads", func() {
		req.Criteria.Limit = 3
		req.Sections = []browse.Field{{Column: criteria.GroupField{Name: "year", Granularity: "value"}}}
		repo.beforeLoad = func() {
			repo.beforeLoad = nil
			Expect(repo.MarkMissing(ctx, true, &model.MediaFile{ID: "a"})).To(Succeed())
		}
		items, page, err := browse.List(ctx, repo, req, id)
		Expect(err).NotTo(HaveOccurred())
		Expect(items).To(HaveExactElements(HaveField("ID", "b"), HaveField("ID", "c")))
		Expect(page.Total).To(HaveValue(Equal(2)))
		Expect(page.Sections).To(HaveExactElements(
			SatisfyAll(HaveField("Key", "1990"), HaveField("Count", 1)),
			SatisfyAll(HaveField("Key", "1995"), HaveField("Offset", HaveValue(Equal(1))))))
	})

	It("replays expanded positions while statistics count only the filtered tracks", func() {
		req.Criteria.Expression = criteria.Is{"year": 1990}
		req.Criteria.Limit = 3
		req.Sections = []browse.Field{{Column: criteria.GroupField{Name: "genre", Granularity: "value", Multi: true}}}
		req.Stats = []criteria.StatField{{Name: "year"}}
		items, page, err := browse.List(ctx, repo, req, id)
		Expect(err).NotTo(HaveOccurred())
		Expect(items).To(HaveExactElements(HaveField("ID", "b"), HaveField("ID", "a"), HaveField("ID", "b")))
		Expect(page.Total).To(HaveValue(Equal(3)))
		Expect(page.Stats.Count).To(Equal(2))
	})
})
