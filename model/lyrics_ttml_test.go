package model

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("parseTTML", func() {
	Describe("Multi-language and timing", func() {
		It("should parse multiple language divs with inherited offsets and frame/tick timing", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttp="http://www.w3.org/ns/ttml#parameter" ttp:frameRate="30" ttp:subFrameRate="2" ttp:tickRate="10">
  <body>
    <div xml:lang="eng" begin="1s">
      <p begin="2s">Line one</p>
      <p begin="00:00:04:15.1"><span>Line two</span><br/>with break</p>
    </div>
    <div xml:lang="por">
      <p begin="45t">Linha</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(2))

			By("parsing the English track")
			eng := list[0]
			Expect(eng.Lang).To(Equal("eng"))
			Expect(eng.Synced).To(BeTrue())
			Expect(eng.Line[0].Start).To(Equal(new(int64(3000))))
			Expect(eng.Line[0].Value).To(Equal("Line one"))
			Expect(eng.Line[1].Start).To(Equal(new(int64(4517))))
			Expect(eng.Line[1].Value).To(Equal("Line two\nwith break"))

			By("parsing the Portuguese track")
			por := list[1]
			Expect(por.Lang).To(Equal("por"))
			Expect(por.Line[0].Start).To(Equal(new(int64(4500))))
			Expect(por.Line[0].Value).To(Equal("Linha"))
		})
	})

	Describe("Unsupported cue handling", func() {
		It("should skip wallclock cues and keep valid ones", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div>
      <p begin="wallclock(2026-01-01T00:00:00Z)">Skip me</p>
      <p begin="1s">Keep me</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(1000))))
			Expect(list[0].Line[0].Value).To(Equal("Keep me"))
		})
	})

	Describe("Begin/End/Dur with inheritance", func() {
		It("should correctly accumulate nested timing from body, div, and p elements", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng" begin="10s">
    <div begin="5s" dur="8s">
      <p begin="1s" dur="2s">First line</p>
      <p begin="3s" end="5s">Second line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Lang).To(Equal("eng"))
			Expect(list[0].Line).To(HaveLen(2))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(16000))))
			Expect(list[0].Line[0].Value).To(Equal("First line"))
			Expect(list[0].Line[1].Start).To(Equal(new(int64(18000))))
			Expect(list[0].Line[1].Value).To(Equal("Second line"))
		})
	})

	Describe("Non-standard bare second offsets", func() {
		It("should parse bare decimal numbers as seconds", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng" begin="10">
    <div>
      <p begin="0.170">First line</p>
      <p begin="3.710">Second line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(2))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(10170))))
			Expect(list[0].Line[0].Value).To(Equal("First line"))
			Expect(list[0].Line[1].Start).To(Equal(new(int64(13710))))
			Expect(list[0].Line[1].Value).To(Equal("Second line"))
		})
	})

	Describe("Word timing tokens", func() {
		It("should extract timed tokens from spans including background role", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <body xml:lang="eng">
    <div>
      <p begin="00:01.000" end="00:03.000">
        <span begin="00:01.000" end="00:01.400">He</span><span begin="00:01.400" end="00:01.800">llo</span>
        <span ttm:role="x-bg"><span begin="00:02.000" end="00:02.500">echo</span></span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Agents).To(Equal([]Agent{
				{ID: "main", Role: "main"},
				{ID: "__nd_bg__|main", Role: "bg"},
			}))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Start).To(Equal(new(int64(1000))))
			Expect(line.Value).To(Equal("Hello echo"))
			Expect(line.End).To(Equal(new(int64(3000))))
			Expect(line.Cue).To(HaveLen(3))

			Expect(line.Cue[0]).To(Equal(Cue{Start: new(int64(1000)), End: new(int64(1400)), Value: "He", ByteStart: 0, ByteEnd: 1, AgentID: "main"}))
			Expect(line.Cue[1]).To(Equal(Cue{Start: new(int64(1400)), End: new(int64(1800)), Value: "llo", ByteStart: 2, ByteEnd: 4, AgentID: "main"}))
			Expect(line.Cue[2]).To(Equal(Cue{Start: new(int64(2000)), End: new(int64(2500)), Value: "echo", ByteStart: 6, ByteEnd: 9, AgentID: "__nd_bg__|main"}))
		})

		It("should append role tokens exactly instead of using substring matches", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <body xml:lang="eng">
    <div>
      <p begin="00:01.000" end="00:03.000" ttm:role="not-x-bg"><span begin="00:01.000" end="00:01.400">Lead</span><span ttm:role="x-bg"><span begin="00:02.000" end="00:02.500">Echo</span></span></p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)

			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Agents).To(Equal([]Agent{
				{ID: "main", Role: "main"},
				{ID: "__nd_bg__|main", Role: "bg"},
			}))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Cue).To(HaveLen(2))
			Expect(list[0].Line[0].Cue[0].AgentID).To(Equal("main"))
			Expect(list[0].Line[0].Cue[1].AgentID).To(Equal("__nd_bg__|main"))
		})

		It("should parse named TTML agents into main, voice, and group roles", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <head>
    <metadata>
      <ttm:agent xml:id="v1" type="person"><ttm:name>Chris Martin</ttm:name></ttm:agent>
      <ttm:agent xml:id="v2" type="person"><ttm:name>Jin</ttm:name></ttm:agent>
      <ttm:agent xml:id="v1000" type="group"><ttm:name>All</ttm:name></ttm:agent>
    </metadata>
  </head>
  <body xml:lang="eng">
    <div>
      <p begin="1s" end="2s" ttm:agent="v1"><span begin="1s" end="1.5s">You</span></p>
      <p begin="2s" end="3s" ttm:agent="v2"><span begin="2s" end="2.5s">and</span></p>
      <p begin="3s" end="4s" ttm:agent="v1000"><span begin="3s" end="3.5s">All</span></p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Agents).To(Equal([]Agent{
				{ID: "v1", Role: "main", Name: "Chris Martin"},
				{ID: "v2", Role: "voice", Name: "Jin"},
				{ID: "v1000", Role: "group", Name: "All"},
			}))
			Expect(list[0].Line[0].Cue[0].AgentID).To(Equal("v1"))
			Expect(list[0].Line[1].Cue[0].AgentID).To(Equal("v2"))
			Expect(list[0].Line[2].Cue[0].AgentID).To(Equal("v1000"))
		})

		It("should avoid collisions between derived background agents and explicit TTML agent ids", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <head>
    <metadata>
      <ttm:agent xml:id="lead" type="person"><ttm:name>Lead</ttm:name></ttm:agent>
      <ttm:agent xml:id="lead__bg" type="person"><ttm:name>Existing Background Id</ttm:name></ttm:agent>
    </metadata>
  </head>
  <body xml:lang="eng">
    <div>
      <p begin="1s" end="2s" ttm:agent="lead">
        <span begin="1s" end="1.4s">Lead</span>
        <span ttm:role="x-bg"><span begin="1.5s" end="1.8s">Echo</span></span>
      </p>
      <p begin="2s" end="3s" ttm:agent="lead__bg">
        <span begin="2s" end="2.5s">Named</span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Agents).To(Equal([]Agent{
				{ID: "lead", Role: "main", Name: "Lead"},
				{ID: "__nd_bg__|lead", Role: "bg", Name: "Lead"},
				{ID: "lead__bg", Role: "voice", Name: "Existing Background Id"},
			}))
			Expect(list[0].Line).To(HaveLen(2))
			Expect(list[0].Line[0].Cue).To(HaveLen(2))
			Expect(list[0].Line[0].Cue[0].AgentID).To(Equal("lead"))
			Expect(list[0].Line[0].Cue[1].AgentID).To(Equal("__nd_bg__|lead"))
			Expect(list[0].Line[1].Cue).To(HaveLen(1))
			Expect(list[0].Line[1].Cue[0].AgentID).To(Equal("lead__bg"))
		})

		It("should fill missing cue agent ids with the resolved main agent", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <head>
    <metadata>
      <ttm:agent xml:id="guest" type="person"><ttm:name>Guest Vocal</ttm:name></ttm:agent>
    </metadata>
  </head>
  <body xml:lang="eng">
    <div>
      <p begin="1s" end="3s">
        <span begin="1s" end="1.4s">Lead</span>
        <span begin="2s" end="2.4s" ttm:agent="guest">Guest</span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Agents).To(Equal([]Agent{
				{ID: "guest", Role: "main", Name: "Guest Vocal"},
			}))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Cue).To(HaveLen(2))
			Expect(list[0].Line[0].Cue[0].AgentID).To(Equal("guest"))
			Expect(list[0].Line[0].Cue[1].AgentID).To(Equal("guest"))
		})
	})

	Describe("Whitespace handling", func() {
		It("should collapse pretty-print indentation between spans into single spaces, not line breaks", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <body xml:lang="eng">
    <div>
      <p begin="1:22.889" end="1:26.859" ttm:agent="v2">
        <span begin="1:22.889" end="1:23.127">It</span>
        <span begin="1:23.374" end="1:23.938">in,</span>
        <span ttm:role="x-bg">
          <span begin="1:23.881" end="1:24.243">(When you</span>
          <span begin="1:26.232" end="1:26.859">slide)</span>
        </span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Value).To(Equal("It in, (When you slide)"))
			Expect(line.Value).ToNot(ContainSubstring("\n"))
			Expect(line.Cue).To(HaveLen(4))
			Expect(line.Cue[0]).To(Equal(Cue{Start: new(int64(82889)), End: new(int64(83127)), Value: "It", ByteStart: 0, ByteEnd: 1, AgentID: "v2"}))
			Expect(line.Cue[1]).To(Equal(Cue{Start: new(int64(83374)), End: new(int64(83938)), Value: "in,", ByteStart: 3, ByteEnd: 5, AgentID: "v2"}))
			Expect(line.Cue[2]).To(Equal(Cue{Start: new(int64(83881)), End: new(int64(84243)), Value: "(When you", ByteStart: 7, ByteEnd: 15, AgentID: "__nd_bg__|v2"}))
			Expect(line.Cue[3]).To(Equal(Cue{Start: new(int64(86232)), End: new(int64(86859)), Value: "slide)", ByteStart: 17, ByteEnd: 22, AgentID: "__nd_bg__|v2"}))
		})

		It("should preserve explicit <br/> as a line break", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <body xml:lang="eng">
    <div>
      <p begin="00:01.000" end="00:03.000">
        <span begin="00:01.000" end="00:01.400">first</span>
        <br/>
        <span begin="00:02.000" end="00:02.500">second</span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Value).To(Equal("first\nsecond"))
		})

		It("should only collapse XML whitespace, leaving other Unicode spaces intact", func() {
			// Whitespace collapsing only touches the XML S characters
			// (space/tab/CR/LF). Other Unicode spaces like U+3000 are left as-is:
			// the U+3000 inside a span survives, while the pretty-print newline
			// between spans still collapses to a single space.
			content := []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
				"<tt xmlns=\"http://www.w3.org/ns/ttml\">\n" +
				"  <body xml:lang=\"jpn\">\n" +
				"    <div>\n" +
				"      <p begin=\"00:01.000\" end=\"00:03.000\">\n" +
				"        <span begin=\"00:01.000\" end=\"00:01.400\">あ　い</span>\n" +
				"        <span begin=\"00:02.000\" end=\"00:02.500\">う</span>\n" +
				"      </p>\n" +
				"    </div>\n" +
				"  </body>\n" +
				"</tt>")

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Value).To(Equal("あ　い う"))
			Expect(list[0].Line[0].Cue[0].Value).To(Equal("あ　い"))
		})
	})

	Describe("Interleaved background cue timing", func() {
		It("should not corrupt a main cue's end time when a background cue is earlier in time", func() {
			// Background spans (x-bg) appear after the main spans in document order
			// but their timings interleave with the main timeline. End-time
			// normalization must be per agent so the last main cue keeps its real
			// end instead of collapsing to its own start.
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata">
  <body xml:lang="eng">
    <div>
      <p begin="1:22.889" end="1:26.859" ttm:agent="v2"><span begin="1:25.593" end="1:25.934">real</span> <span begin="1:25.934" end="1:26.751">slow</span> <span ttm:role="x-bg"><span begin="1:23.881" end="1:24.243">(When you</span> <span begin="1:26.232" end="1:26.859">slide)</span></span></p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Cue).To(HaveLen(4))

			cuesByAgent := map[string][]Cue{}
			for _, c := range line.Cue {
				cuesByAgent[c.AgentID] = append(cuesByAgent[c.AgentID], c)
			}

			mainCues := cuesByAgent["v2"]
			Expect(mainCues).To(HaveLen(2))
			Expect(*mainCues[0].End).To(Equal(int64(85934))) // "real"
			// "slow" must keep its real end (86751), not collapse to its start.
			Expect(*mainCues[1].Start).To(Equal(int64(85934)))
			Expect(*mainCues[1].End).To(Equal(int64(86751)))

			bgCues := cuesByAgent["__nd_bg__|v2"]
			Expect(bgCues).To(HaveLen(2))
			Expect(*bgCues[0].End).To(Equal(int64(84243))) // "(When you"
			Expect(*bgCues[1].End).To(Equal(int64(86859))) // "slide)"
		})
	})

	Describe("Ambiguous decimal timing", func() {
		It("should prefer absolute timing when values fall inside parent window", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div begin="37.870" end="45.570">
      <p begin="43.444" end="45.570">
        <span begin="43.444" end="43.716">go</span>
        <span begin="43.716" end="43.887">go</span>
      </p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Start).To(Equal(new(int64(43444))))
			Expect(line.Value).To(Equal("go go"))
			Expect(line.End).To(Equal(new(int64(45570))))
			Expect(line.Cue).To(HaveLen(2))
			Expect(line.Cue[0]).To(Equal(Cue{Start: new(int64(43444)), End: new(int64(43716)), Value: "go", ByteStart: 0, ByteEnd: 1}))
			Expect(line.Cue[1]).To(Equal(Cue{Start: new(int64(43716)), End: new(int64(43887)), Value: "go", ByteStart: 3, ByteEnd: 4}))
		})
	})

	Describe("Apple iTunes timing", func() {
		It("should read suffixed times as absolute when itunes:timing is declared", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Line">
  <body xml:lang="es">
    <div begin="15.579s" end="35.662s">
      <p begin="15.579s" end="19.368s">Y volverán los ángeles</p>
      <p begin="22.649s" end="26.327s">A despertarse con tu café</p>
    </div>
    <div begin="36.79s" end="62.644s">
      <p begin="36.79s" end="40.5s">Second div line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(3))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(15579))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(19368))))
			Expect(list[0].Line[1].Start).To(Equal(new(int64(22649))))
			Expect(list[0].Line[1].End).To(Equal(new(int64(26327))))
			Expect(list[0].Line[2].Start).To(Equal(new(int64(36790))))
			Expect(list[0].Line[2].End).To(Equal(new(int64(40500))))
		})

		It("should read suffixed times as absolute when only the itunes namespace is declared", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal">
  <body xml:lang="es">
    <div begin="15.579s" end="35.662s">
      <p begin="15.579s" end="19.368s">Y volverán los ángeles</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(15579))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(19368))))
		})

		It("should parse every line of the issue sample at its written times", func() {
			content := []byte(`<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Line" xml:lang="es"><head><metadata><iTunesMetadata xmlns="http://music.apple.com/lyric-ttml-internal" leadingSilence="0.140"><translations/><songwriters><songwriter>Tiziano Ferro</songwriter></songwriters><audio lyricOffset="0.139" role="spatial"/></iTunesMetadata></metadata></head><body dur="4:24.987"><div begin="15.579s" end="35.662s"><p begin="15.579s" end="19.368s">Y volverán los ángeles</p><p begin="22.649s" end="26.327s">A despertarse con tu café</p><p begin="27.566s" end="33.509s">Pasará distraída la noticia de nosotros</p><p begin="34.951s" end="35.662s">Eh</p></div><div begin="36.79s" end="62.644s"><p begin="36.79s" end="40.671s">Y dicen que me servirá</p><p begin="43.728s" end="47.304s">Lo que no mata, fuerza te da</p><p begin="48.615s" end="54.649s">Mientras pasa el sonido de tu voz por la TV</p><p begin="55.878s" end="58.438s">Por la radio, el teléfono</p><p begin="58.54s" end="62.644s">Resonará tu adiós</p></div><div begin="63.142s" end="84.333s"><p begin="63.142s" end="69.908s">De tardes negras</p><p begin="69.908s" end="73.727s">Que no hay tiempo ni espacio</p><p begin="73.727s" end="76.998s">Y nadie nunca entenderá</p><p begin="76.998s" end="84.333s">Quedarte puedes</p></div><div begin="84.445s" end="105.443s"><p begin="84.445s" end="88.772s">Porque la vida duele</p><p begin="88.874s" end="93.069s">Duele demasiado aquí sin ti</p><p begin="94.502s" end="100.284s">Aquí sin ti, aquií sin ti</p><p begin="100.729s" end="105.443s">Eh-eh, eh-eh, uh-uh</p></div><div begin="107.312s" end="133.389s"><p begin="107.312s" end="112.452s">Aquí yo estoy y tú no estás</p><p begin="114.21s" end="118.294s">Y me distrae la publicidad</p><p begin="119.421s" end="121.829s">Entre horarios y el tráfico</p><p begin="122.032s" end="125.303s">Trabajo y pienso en ti</p><p begin="126.421s" end="129.102s">Entre puerta y teléfono</p><p begin="129.102s" end="133.389s">Tu foto me hablará</p></div><div begin="133.783s" end="163.68s"><p begin="133.783s" end="140.457s">De tardes negras</p><p begin="140.457s" end="144.46s">Que no hay tiempo ni espacio</p><p begin="144.46s" end="147.517s">Y nadie nunca entenderá</p><p begin="147.619s" end="154.588s">Quedarte puedes</p><p begin="154.7s" end="159.362s">Porque la vida duele</p><p begin="159.474s" end="163.68s">Duele demasiado aquí sin ti</p></div><div begin="164.493s" end="179.599s"><p begin="164.493s" end="170.1s">Y lucho contra el silencio hablando con él</p><p begin="170.517s" end="176.124s">Y he limado tu ausencia solo, junto a mis brazos</p><p begin="176.226s" end="177.851s">Y si me quieres</p><p begin="177.963s" end="179.599s">Tú ya no me verás</p></div><div begin="179.71s" end="186.669s"><p begin="179.71s" end="181.447s">Si menos me quieres</p><p begin="181.447s" end="183.185s">Yo más estaré allí</p><p begin="183.185s" end="185.044s">Y si me quieres</p><p begin="185.044s" end="186.669s">Tú ya no me verás</p></div><div begin="186.669s" end="207.139s"><p begin="186.669s" end="188.467s">Si menos me quieres</p><p begin="188.467s" end="190.214s">Yo más estaré allí</p><p begin="190.214s" end="193.282s">Yo más estaré allí, allí, allí</p><p begin="193.282s" end="200.658s">Lo juro</p><p begin="201.684s" end="207.139s">(Uh-uh-uh-uh, uh-uh-uh-uh)</p></div><div begin="207.748s" end="228.686s"><p begin="207.748s" end="214.626s">De tardes negras</p><p begin="214.829s" end="218.517s">Que no hay tiempo ni espacio</p><p begin="218.618s" end="221.646s">Y nadie nunca entenderá</p><p begin="221.646s" end="228.686s">Quedarte puedes</p></div><div begin="228.787s" end="257.1s"><p begin="228.787s" end="233.389s">Porque la vida duele</p><p begin="233.389s" end="237.991s">Duele demasiado aquí sin ti</p><p begin="239.322s" end="241.78s">Aquí sin ti</p><p begin="243.101s" end="249.322s">Aquí sin ti, eh-eh, eh-eh</p><p begin="249.958s" end="257.1s">Aquí sin ti</p></div></body></tt>`)

			expected := [][2]int64{{15579, 19368}, {22649, 26327}, {27566, 33509}, {34951, 35662}, {36790, 40671}, {43728, 47304}, {48615, 54649}, {55878, 58438}, {58540, 62644}, {63142, 69908}, {69908, 73727}, {73727, 76998}, {76998, 84333}, {84445, 88772}, {88874, 93069}, {94502, 100284}, {100729, 105443}, {107312, 112452}, {114210, 118294}, {119421, 121829}, {122032, 125303}, {126421, 129102}, {129102, 133389}, {133783, 140457}, {140457, 144460}, {144460, 147517}, {147619, 154588}, {154700, 159362}, {159474, 163680}, {164493, 170100}, {170517, 176124}, {176226, 177851}, {177963, 179599}, {179710, 181447}, {181447, 183185}, {183185, 185044}, {185044, 186669}, {186669, 188467}, {188467, 190214}, {190214, 193282}, {193282, 200658}, {201684, 207139}, {207748, 214626}, {214829, 218517}, {218618, 221646}, {221646, 228686}, {228787, 233389}, {233389, 237991}, {239322, 241780}, {243101, 249322}, {249958, 257100}}

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(len(expected)))
			for i, want := range expected {
				Expect(list[0].Line[i].Start).To(Equal(new(want[0])), "line %d start", i)
				Expect(list[0].Line[i].End).To(Equal(new(want[1])), "line %d end", i)
			}
		})

		It("should read suffixed times as absolute when itunes:timing has no namespace declaration", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" itunes:timing="Word">
  <body xml:lang="eng">
    <div begin="10s" end="20s">
      <p begin="10s" end="12s">Line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(10000))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(12000))))
		})

		It("should read ms, m and h suffixes as absolute in Apple files and relative otherwise", func() {
			apple := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Line">
  <body xml:lang="eng">
    <div begin="1m" end="2m">
      <p begin="61500ms" end="1.5m">Line</p>
      <p begin="1h" end="1.01h">Later</p>
    </div>
  </body>
</tt>`)
			list, err := parseTTML("xxx", apple)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(61500))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(90000))))
			Expect(list[0].Line[1].Start).To(Equal(new(int64(3600000))))
			Expect(list[0].Line[1].End).To(Equal(new(int64(3636000))))

			plain := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div begin="1m">
      <p begin="1500ms" end="2m">Line</p>
    </div>
  </body>
</tt>`)
			list, err = parseTTML("xxx", plain)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(61500))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(181500))))
		})

		It("should keep suffixed times relative when only xml:base carries the itunes URI", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xml:base="http://music.apple.com/lyric-ttml-internal">
  <body xml:lang="eng">
    <div begin="1s">
      <p begin="2s">Relative line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Start).To(Equal(new(int64(3000))))
		})

		It("should read suffixed times as absolute when the itunes namespace is the default namespace", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://music.apple.com/lyric-ttml-internal">
  <body xml:lang="eng">
    <div begin="10s" end="20s">
      <p begin="10s" end="12s">Line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(10000))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(12000))))
		})

		It("should activate absolute times for any itunes:timing value", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" itunes:timing="None">
  <body xml:lang="eng">
    <div begin="10s" end="20s">
      <p begin="10s" end="12s">Line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(10000))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(12000))))
		})

		It("should not activate absolute times when the declaration is only on a div", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Line" begin="1s">
      <p begin="2s">Relative line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(3000))))
		})

		It("should keep dur as a duration in Apple files", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Line">
  <body xml:lang="eng">
    <div begin="10s" end="20s">
      <p begin="15s" dur="2s">Line</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Start).To(Equal(new(int64(15000))))
			Expect(list[0].Line[0].End).To(Equal(new(int64(17000))))
		})

		It("should read word span times as absolute in Apple files", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Word">
  <body xml:lang="eng">
    <div begin="10s" end="20s">
      <p begin="10s" end="12s"><span begin="10s" end="10.5s">Hel</span><span begin="10.5s" end="11s">lo</span></p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list[0].Line[0].Cue).To(HaveLen(2))
			Expect(list[0].Line[0].Cue[0].Start).To(Equal(new(int64(10000))))
			Expect(list[0].Line[0].Cue[0].End).To(Equal(new(int64(10500))))
			Expect(list[0].Line[0].Cue[1].Start).To(Equal(new(int64(10500))))
			Expect(list[0].Line[0].Cue[1].End).To(Equal(new(int64(11000))))
		})
	})

	Describe("Unsynced fallback", func() {
		It("should return unsynced lyrics when no timing is present", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body>
    <div>
      <p>No timing here</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Lang).To(Equal("xxx"))
			Expect(list[0].Synced).To(BeFalse())
			Expect(list[0].Line).To(HaveLen(1))
			Expect(list[0].Line[0].Start).To(BeNil())
			Expect(list[0].Line[0].Value).To(Equal("No timing here"))
		})
	})

	Describe("Metadata tracks", func() {
		It("should produce main, translation, and pronunciation tracks from iTunesMetadata", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal">
  <head>
    <metadata>
      <iTunesMetadata xmlns="http://music.apple.com/lyric-ttml-internal">
        <translations>
          <translation xml:lang="es">
            <text for="L1">Hola</text>
            <text for="MISSING">Skip me</text>
          </translation>
        </translations>
        <transliterations>
          <transliteration xml:lang="ja-Latn">
            <text for="L2"><span begin="00:02.000" end="00:02.300" xmlns="http://www.w3.org/ns/ttml">ko</span><span begin="00:02.300" end="00:02.600" xmlns="http://www.w3.org/ns/ttml">nni</span></text>
          </transliteration>
        </transliterations>
      </iTunesMetadata>
    </metadata>
  </head>
  <body xml:lang="ja">
    <div>
      <p begin="00:01.000" end="00:01.500" itunes:key="L1">こんにちは</p>
      <p begin="00:02.000" end="00:02.700" itunes:key="L2">こんばんは</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(3))

			By("checking the main track")
			main := list[0]
			Expect(main.Kind).To(Equal("main"))
			Expect(main.Lang).To(Equal("ja"))
			Expect(main.Line).To(HaveLen(2))

			By("checking the translation track")
			translation := list[1]
			Expect(translation.Kind).To(Equal("translation"))
			Expect(translation.Lang).To(Equal("es"))
			Expect(translation.Line).To(HaveLen(1))
			Expect(translation.Line[0].Start).To(Equal(new(int64(1000))))
			Expect(translation.Line[0].Value).To(Equal("Hola"))
			Expect(translation.Line[0].End).To(Equal(new(int64(1500))))

			By("checking the pronunciation track")
			pronunciation := list[2]
			Expect(pronunciation.Kind).To(Equal("pronunciation"))
			Expect(pronunciation.Lang).To(Equal("ja-latn"))
			Expect(pronunciation.Line).To(HaveLen(1))
			Expect(pronunciation.Line[0].Start).To(Equal(new(int64(2000))))
			Expect(pronunciation.Line[0].Value).To(Equal("konni"))
			Expect(pronunciation.Line[0].End).To(Equal(new(int64(2600))))
			Expect(pronunciation.Line[0].Cue).To(HaveLen(2))
			Expect(pronunciation.Line[0].Cue[0]).To(Equal(Cue{Start: new(int64(2000)), End: new(int64(2300)), Value: "ko", ByteStart: 0, ByteEnd: 1}))
			Expect(pronunciation.Line[0].Cue[1]).To(Equal(Cue{Start: new(int64(2300)), End: new(int64(2600)), Value: "nni", ByteStart: 2, ByteEnd: 4}))
		})
	})

	Describe("Trailing punctuation outside timed spans", func() {
		It("should fold an orphan closing parenthesis into the preceding cue", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata" xmlns:itunes="http://music.apple.com/lyric-ttml-internal">
  <head>
    <metadata>
      <iTunesMetadata xmlns="http://music.apple.com/lyric-ttml-internal">
        <transliterations>
          <transliteration xml:lang="ko-Latn">
            <text for="L1"><span ttm:role="x-bg"><span begin="9.111" end="9.500" xmlns="http://www.w3.org/ns/ttml">(Ooh</span>)</span> <span begin="9.400" end="10.096" xmlns="http://www.w3.org/ns/ttml">eo ri</span></text>
          </transliteration>
        </transliterations>
      </iTunesMetadata>
    </metadata>
  </head>
  <body xml:lang="ko">
    <div>
      <p begin="9.111" end="11.303" itunes:key="L1">어리숙하다</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())

			var pronunciation *Lyrics
			for i := range list {
				if list[i].Kind == "pronunciation" {
					pronunciation = &list[i]
					break
				}
			}
			Expect(pronunciation).ToNot(BeNil())
			Expect(pronunciation.Line).To(HaveLen(1))

			line := pronunciation.Line[0]
			Expect(line.Value).To(Equal("(Ooh) eo ri"))
			Expect(line.Cue).To(HaveLen(2))
			Expect(line.Cue[0]).To(Equal(Cue{
				Start:     new(int64(9111)),
				End:       new(int64(9500)),
				Value:     "(Ooh)",
				ByteStart: 0,
				ByteEnd:   4,
				AgentID:   "__nd_bg__|main",
			}))
			Expect(line.Cue[1]).To(Equal(Cue{
				Start:     new(int64(9400)),
				End:       new(int64(10096)),
				Value:     "eo ri",
				ByteStart: 6,
				ByteEnd:   10,
				AgentID:   "main",
			}))
		})

		It("should attach a closing parenthesis when the opening is outside the timed span", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div>
      <p begin="1.000" end="2.000">(<span begin="1.000" end="1.500">Ooh</span>)</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Value).To(Equal("(Ooh)"))
			Expect(line.Cue).To(HaveLen(1))
			Expect(line.Cue[0].Value).To(Equal("Ooh)"))
			Expect(line.Cue[0].ByteStart).To(Equal(1))
			Expect(line.Cue[0].ByteEnd).To(Equal(4))
		})

		It("should fold other immediately adjacent punctuation into the preceding cue", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div>
      <p begin="1.000" end="2.000"><span begin="1.000" end="1.500">Ooh</span>]},.!?;:…</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Value).To(Equal("Ooh]},.!?;:…"))
			Expect(line.Cue).To(HaveLen(1))
			Expect(line.Cue[0].Value).To(Equal("Ooh]},.!?;:…"))
		})

		It("should fold punctuation split across adjacent text pieces", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div>
      <p begin="1.000" end="2.000"><span begin="1.000" end="1.500">Ooh</span>.<!--c-->.<!--c-->.<!--c-->.</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Value).To(Equal("Ooh...."))
			Expect(line.Cue).To(HaveLen(1))
			Expect(line.Cue[0].Value).To(Equal("Ooh...."))
		})

		It("should not fold punctuation after preserved Unicode whitespace", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml">
  <body xml:lang="eng">
    <div>
      <p begin="1.000" end="2.000"><span begin="1.000" end="1.500">Ooh&#xA0;</span>)</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())
			Expect(list).To(HaveLen(1))
			Expect(list[0].Line).To(HaveLen(1))

			line := list[0].Line[0]
			Expect(line.Value).To(Equal("Ooh\u00a0)"))
			Expect(line.Cue).To(HaveLen(1))
			Expect(line.Cue[0].Value).To(Equal("Ooh\u00a0"))
		})
	})

	Describe("Pronunciation with bare decimal end times", func() {
		It("should correctly parse bare decimal times in transliteration spans", func() {
			content := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:itunes="http://music.apple.com/lyric-ttml-internal">
  <head>
    <metadata>
      <iTunesMetadata xmlns="http://music.apple.com/lyric-ttml-internal">
        <transliterations>
          <transliteration xml:lang="ja-Latn">
            <text for="L1"><span begin="2.747" end="3.018" xmlns="http://www.w3.org/ns/ttml">I</span> <span begin="3.018" end="3.179" xmlns="http://www.w3.org/ns/ttml">woke</span> <span begin="3.179" end="3.582" xmlns="http://www.w3.org/ns/ttml">up</span></text>
          </transliteration>
        </transliterations>
      </iTunesMetadata>
    </metadata>
  </head>
  <body xml:lang="ja">
    <div>
      <p begin="00:02.747" end="00:04.000" itunes:key="L1">起きた</p>
    </div>
  </body>
</tt>`)

			list, err := parseTTML("xxx", content)
			Expect(err).ToNot(HaveOccurred())

			var pronunciation *Lyrics
			for i := range list {
				if list[i].Kind == "pronunciation" {
					pronunciation = &list[i]
					break
				}
			}
			Expect(pronunciation).ToNot(BeNil())
			Expect(pronunciation.Line).To(HaveLen(1))

			line := pronunciation.Line[0]
			Expect(line.Start).To(Equal(new(int64(2747))))
			Expect(line.Value).To(Equal("I woke up"))
			Expect(line.Cue).To(HaveLen(3))
			Expect(line.Cue[0]).To(Equal(Cue{Start: new(int64(2747)), End: new(int64(3018)), Value: "I", ByteStart: 0, ByteEnd: 0}))
			Expect(line.Cue[1]).To(Equal(Cue{Start: new(int64(3018)), End: new(int64(3179)), Value: "woke", ByteStart: 2, ByteEnd: 5}))
			Expect(line.Cue[2]).To(Equal(Cue{Start: new(int64(3179)), End: new(int64(3582)), Value: "up", ByteStart: 7, ByteEnd: 8}))
		})
	})
})
