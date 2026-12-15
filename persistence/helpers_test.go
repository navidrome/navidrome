package persistence

import (
	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Helpers", func() {
	DescribeTable("toSnakeCase",
		func(in, expected string) { Expect(toSnakeCase(in)).To(Equal(expected)) },
		Entry("camelCase", "camelCase", "camel_case"),
		Entry("PascalCase", "PascalCase", "pascal_case"),
		Entry("ALLCAPS", "ALLCAPS", "allcaps"),
		Entry("snake_case", "snake_case", "snake_case"),
	)
	DescribeTable("toCamelCase",
		func(in, expected string) { Expect(toCamelCase(in)).To(Equal(expected)) },
		Entry("snake_case", "snake_case", "snakeCase"),
		Entry("PascalCase", "PascalCase", "PascalCase"),
		Entry("camelCase", "camelCase", "camelCase"),
		Entry("ALLCAPS", "ALLCAPS", "ALLCAPS"),
	)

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
