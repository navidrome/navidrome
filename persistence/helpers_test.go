package persistence

import (
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Helpers", func() {
	Describe("toSnakeCase", func() {
		It("converts camelCase", func() {
			Expect(toSnakeCase("camelCase")).To(Equal("camel_case"))
		})
		It("converts PascalCase", func() {
			Expect(toSnakeCase("PascalCase")).To(Equal("pascal_case"))
		})
		It("converts ALLCAPS", func() {
			Expect(toSnakeCase("ALLCAPS")).To(Equal("allcaps"))
		})
		It("does not converts snake_case", func() {
			Expect(toSnakeCase("snake_case")).To(Equal("snake_case"))
		})
	})
	Describe("toCamelCase", func() {
		It("converts snake_case", func() {
			Expect(toCamelCase("snake_case")).To(Equal("snakeCase"))
		})
		It("converts PascalCase", func() {
			Expect(toCamelCase("PascalCase")).To(Equal("PascalCase"))
		})
		It("converts camelCase", func() {
			Expect(toCamelCase("camelCase")).To(Equal("camelCase"))
		})
		It("converts ALLCAPS", func() {
			Expect(toCamelCase("ALLCAPS")).To(Equal("ALLCAPS"))
		})
	})
	Describe("toSQLArgs", func() {
		type Embed struct{}
		type Model struct {
			Embed     `structs:"-"`
			ID        string     `structs:"id" json:"id"`
			AlbumId   string     `structs:"album_id" json:"albumId"`
			PlayCount int        `structs:"play_count" json:"playCount"`
			UpdatedAt *time.Time `structs:"updated_at"`
			CreatedAt time.Time  `structs:"created_at"`
		}

		It("returns a map with snake_case keys", func() {
			now := time.Now()
			m := &Model{ID: "123", AlbumId: "456", CreatedAt: now, UpdatedAt: &now, PlayCount: 2}
			args, err := toSQLArgs(m)
			Expect(err).ToNot(HaveOccurred())
			Expect(args["id"]).To(Equal("123"))
			Expect(args["album_id"]).To(Equal("456"))
			Expect(args["play_count"]).To(Equal(2))
			Expect(args["updated_at"]).To(BeTemporally("~", now))
			Expect(args["created_at"]).To(BeTemporally("~", now))
			Expect(args).ToNot(HaveKey(sqlb.SQL("Embed")))
		})
	})

	Describe("Exists", func() {
		It("constructs the correct EXISTS query", func() {
			e := Exists("album", sqlb.Eq{"id": 1})
			sql, args, err := e.ToSQL()
			Expect(sql).To(BeEquivalentTo("exists (select 1 from album where id = ?)"))
			Expect(args).To(ConsistOf(1))
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("NotExists", func() {
		It("constructs the correct NOT EXISTS query", func() {
			e := NotExists("artist", sqlb.Expr("id = artist_id"))
			sql, args, err := e.ToSQL()
			Expect(sql).To(BeEquivalentTo("not exists (select 1 from artist where id = artist_id)"))
			Expect(args).To(BeEmpty())
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("mapSortOrder", func() {

		It("does not change the sort string if there are no order columns", func() {
			Expect(mapSortOrder("album", "album_name asc")).To(BeEquivalentTo("album_name asc"))
		})

		DescribeTable("maps order columns to a collated expression",
			func(preferSortTags, naturalSorting bool, expected string) {
				conf.Update(func(c *conf.Options) {
					c.PreferSortTags = preferSortTags
					c.EnableNaturalSorting = naturalSorting
				})
				Expect(mapSortOrder("album", "ORDER_ALBUM_NAME asc")).To(BeEquivalentTo(expected))
			},
			Entry("qualified column", false, false,
				"(album.order_album_name collate nocase) asc"),
			Entry("natural collation", false, true,
				"(album.order_album_name collate NATSORT) asc"),
			Entry("sort tags preferred", true, false,
				`(coalesce(nullif(album.sort_album_name,''),album.order_album_name) collate nocase) asc`),
			Entry("sort tags preferred, natural collation", true, true,
				`(coalesce(nullif(album.sort_album_name,''),album.order_album_name) collate NATSORT) asc`),
		)

		It("changes multiple order columns to sort expressions", func() {
			conf.Update(func(c *conf.Options) { c.PreferSortTags = true })
			const sort = "compilation, order_title asc, order_album_artist_name desc, year desc"
			Expect(mapSortOrder("album", sort)).To(BeEquivalentTo(
				`compilation, (coalesce(nullif(album.sort_title,''),album.order_title) collate nocase) asc,` +
					` (coalesce(nullif(album.sort_album_artist_name,''),album.order_album_artist_name) collate nocase) desc, year desc`))
		})
	})

	Describe("naturalSort", func() {

		It("leaves the column alone by default, keeping its declared collation", func() {
			Expect(naturalSort("media_file.title")).To(BeEquivalentTo("media_file.title"))
		})

		It("applies the natural collation when enabled", func() {
			conf.Update(func(c *conf.Options) { c.EnableNaturalSorting = true })
			Expect(naturalSort("media_file.title")).To(BeEquivalentTo("(media_file.title collate NATSORT)"))
		})
	})
})
