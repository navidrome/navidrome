package plugins

import (
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Manifest", func() {
	Describe("UnmarshalJSON", func() {
		It("parses a valid manifest", func() {
			data := []byte(`{
				"name": "Test Plugin",
				"author": "Test Author",
				"version": "1.0.0",
				"description": "A test plugin",
				"website": "https://example.com",
				"permissions": {
					"http": {
						"reason": "Fetch metadata",
						"requiredHosts": ["api.example.com", "*.musicbrainz.org"]
					}
				}
			}`)

			var m Manifest
			err := json.Unmarshal(data, &m)
			Expect(err).ToNot(HaveOccurred())
			Expect(m.Name).To(Equal("Test Plugin"))
			Expect(m.Author).To(Equal("Test Author"))
			Expect(m.Version).To(Equal("1.0.0"))
			Expect(*m.Description).To(Equal("A test plugin"))
			Expect(*m.Website).To(Equal("https://example.com"))
			Expect(m.Permissions.Http).ToNot(BeNil())
			Expect(*m.Permissions.Http.Reason).To(Equal("Fetch metadata"))
			Expect(m.Permissions.Http.RequiredHosts).To(ContainElements("api.example.com", "*.musicbrainz.org"))
		})

		It("returns an error for invalid JSON", func() {
			data := []byte(`{invalid json}`)

			var m Manifest
			err := json.Unmarshal(data, &m)
			Expect(err).To(HaveOccurred())
		})

		DescribeTable("rejects a missing or empty required field",
			func(data, field string) {
				var m Manifest
				err := json.Unmarshal([]byte(data), &m)
				Expect(err).To(MatchError(ContainSubstring(field)))
			},
			Entry("missing name", `{"author": "Test Author", "version": "1.0.0"}`, "name"),
			Entry("missing author", `{"name": "Test Plugin", "version": "1.0.0"}`, "author"),
			Entry("missing version", `{"name": "Test Plugin", "author": "Test Author"}`, "version"),
			Entry("empty name", `{"name": "", "author": "Test Author", "version": "1.0.0"}`, "name"),
			Entry("empty author", `{"name": "Test Plugin", "author": "", "version": "1.0.0"}`, "author"),
			Entry("empty version", `{"name": "Test Plugin", "author": "Test Author", "version": ""}`, "version"),
		)
	})

	Describe("ParseManifest", func() {
		It("returns error for invalid JSON", func() {
			data := []byte(`{invalid}`)

			_, err := ParseManifest(data)
			Expect(err).To(HaveOccurred())
		})

		It("returns error when subsonicapi is requested without users permission", func() {
			data := []byte(`{
				"name": "Test Plugin",
				"author": "Test Author",
				"version": "1.0.0",
				"permissions": {
					"subsonicapi": {}
				}
			}`)

			_, err := ParseManifest(data)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("subsonicapi"))
			Expect(err.Error()).To(ContainSubstring("users"))
		})

		It("reads taskqueue.maxTaskDuration and defaults it to 30", func() {
			m, err := ParseManifest([]byte(`{"name":"t","author":"a","version":"1.0.0",
				"permissions":{"taskqueue":{"maxTaskDuration":600}}}`))
			Expect(err).ToNot(HaveOccurred())
			Expect(m.Permissions.Taskqueue.MaxTaskDuration).To(Equal(600))

			m, err = ParseManifest([]byte(`{"name":"t","author":"a","version":"1.0.0",
				"permissions":{"taskqueue":{}}}`))
			Expect(err).ToNot(HaveOccurred())
			Expect(m.Permissions.Taskqueue.MaxTaskDuration).To(Equal(30))
		})
	})

	Describe("Validate", func() {
		DescribeTable("accepts permission dependencies",
			func(perms *Permissions) {
				m := &Manifest{Name: "Test", Author: "Author", Version: "1.0.0", Permissions: perms}
				Expect(m.Validate()).To(Succeed())
			},
			Entry("subsonicapi with users", &Permissions{Subsonicapi: &SubsonicAPIPermission{}, Users: &UsersPermission{}}),
			Entry("matcher with library", &Permissions{Matcher: &MatcherPermission{}, Library: &LibraryPermission{}}),
			Entry("scrobbleRetriever with users", &Permissions{ScrobbleRetriever: &ScrobbleRetrieverPermission{}, Users: &UsersPermission{}}),
			Entry("unrelated permission", &Permissions{Http: &HTTPPermission{}}),
			Entry("no permissions", nil),
		)

		DescribeTable("rejects missing permission dependencies",
			func(perms *Permissions, errSubstring string) {
				m := &Manifest{Name: "Test", Author: "Author", Version: "1.0.0", Permissions: perms}
				Expect(m.Validate()).To(MatchError(ContainSubstring(errSubstring)))
			},
			Entry("subsonicapi without users", &Permissions{Subsonicapi: &SubsonicAPIPermission{}}, "'subsonicapi' permission requires 'users'"),
			Entry("matcher without library", &Permissions{Matcher: &MatcherPermission{}}, "'matcher' permission requires 'library'"),
			Entry("scrobbleRetriever without users", &Permissions{ScrobbleRetriever: &ScrobbleRetrieverPermission{}}, "'scrobbleRetriever' permission requires 'users'"),
		)

		It("validates manifest with valid config schema", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
				Config: &ConfigDefinition{
					Schema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"api_key": map[string]any{
								"type": "string",
							},
						},
					},
				},
			}

			err := m.Validate()
			Expect(err).ToNot(HaveOccurred())
		})

		It("returns error for invalid config schema", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
				Config: &ConfigDefinition{
					Schema: map[string]any{
						"type": "invalid_type",
					},
				},
			}

			err := m.Validate()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("config schema"))
		})

		It("returns error for invalid config schema - bad minLength", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
				Config: &ConfigDefinition{
					Schema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name": map[string]any{
								"type":      "string",
								"minLength": "not_a_number",
							},
						},
					},
				},
			}

			err := m.Validate()
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("config schema"))
		})
	})

	Describe("ValidateWithCapabilities", func() {
		It("validates scrobbler capability with users permission", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
				Permissions: &Permissions{
					Users: &UsersPermission{},
				},
			}

			err := ValidateWithCapabilities(m, []Capability{CapabilityScrobbler})
			Expect(err).ToNot(HaveOccurred())
		})

		It("returns error when scrobbler capability without users permission", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
			}

			err := ValidateWithCapabilities(m, []Capability{CapabilityScrobbler})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("scrobbler"))
			Expect(err.Error()).To(ContainSubstring("users"))
		})

		DescribeTable("auth capability and permission",
			func(perms *Permissions, caps []Capability, wantErr string) {
				m := &Manifest{Name: "Test", Author: "Author", Version: "1.0.0", Permissions: perms}
				err := ValidateWithCapabilities(m, caps)
				if wantErr == "" {
					Expect(err).ToNot(HaveOccurred())
				} else {
					Expect(err).To(MatchError(ContainSubstring(wantErr)))
				}
			},
			Entry("accepts the capability with auth and users", &Permissions{Auth: &AuthPermission{}, Users: &UsersPermission{}}, []Capability{CapabilityAuth}, ""),
			Entry("rejects the capability without permissions", nil, []Capability{CapabilityAuth}, "auth capability requires"),
			Entry("rejects the capability without users", &Permissions{Auth: &AuthPermission{}}, []Capability{CapabilityAuth}, "auth capability requires"),
			Entry("rejects the capability without auth", &Permissions{Users: &UsersPermission{}}, []Capability{CapabilityAuth}, "auth capability requires"),
			Entry("rejects the permission without the capability", &Permissions{Auth: &AuthPermission{}, Users: &UsersPermission{}}, nil, "'auth' permission requires"),
		)

		It("validates non-scrobbler capability without users permission", func() {
			m := &Manifest{
				Name:    "Test",
				Author:  "Author",
				Version: "1.0.0",
			}

			err := ValidateWithCapabilities(m, []Capability{CapabilityMetadataAgent})
			Expect(err).ToNot(HaveOccurred())
		})
	})
})

var _ = Describe("Permissions.DeclaredNames", func() {
	It("returns nil for a nil receiver", func() {
		var p *Permissions
		Expect(p.DeclaredNames()).To(BeEmpty())
	})

	It("returns all declared names sorted regardless of field order", func() {
		p := &Permissions{
			Http:    &HTTPPermission{},
			Artwork: &ArtworkPermission{},
			Cache:   &CachePermission{},
		}
		Expect(p.DeclaredNames()).To(Equal([]string{"artwork", "cache", "http"}))
	})
})
