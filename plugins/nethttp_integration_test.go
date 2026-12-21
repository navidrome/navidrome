package plugins

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type netHTTPInput struct {
	Method     string      `json:"method,omitempty"`
	URL        string      `json:"url,omitempty"`
	To         string      `json:"to,omitempty"`
	Header     http.Header `json:"header,omitempty"`
	Body       string      `json:"body,omitempty"`
	Opaque     bool        `json:"opaque,omitempty"`
	TimeoutMs  int         `json:"timeoutMs,omitempty"`
	DeadlineMs int         `json:"deadlineMs,omitempty"`
}

type netHTTPOutput struct {
	Status        string      `json:"status"`
	StatusCode    int         `json:"statusCode"`
	Header        http.Header `json:"header"`
	Body          string      `json:"body"`
	ContentLength int64       `json:"contentLength"`
	Error         string      `json:"error"`
	Deadline      bool        `json:"deadline"`
}

type echoed struct {
	Method        string   `json:"method"`
	Multi         []string `json:"multi"`
	ContentType   string   `json:"contentType"`
	ContentLength int64    `json:"contentLength"`
	Body          string   `json:"body"`
}

var _ = Describe("Go PDK net/http transport", Ordered, func() {
	var (
		p   *plugin
		url string
	)

	BeforeAll(func() {
		manager, _ := createTestManagerWithPlugins(nil, "test-nethttp"+PackageExtension)
		p = loadedTestPlugin(manager, "test-nethttp")
	})

	BeforeEach(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Add("X-Multi", "one")
			w.Header().Add("X-Multi", "two")
			err := json.NewEncoder(w).Encode(echoed{Method: r.Method, Multi: r.Header.Values("X-Multi"),
				ContentType: r.Header.Get("Content-Type"), ContentLength: r.ContentLength, Body: string(body)})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		})
		mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/echo", http.StatusTemporaryRedirect)
		})
		mux.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		})
		srv := httptest.NewServer(mux)
		DeferCleanup(srv.Close)
		url = srv.URL
	})

	call := func(fn string, in netHTTPInput) netHTTPOutput {
		GinkgoHelper()
		out, err := callPluginFunction[netHTTPInput, netHTTPOutput](GinkgoT().Context(), p, fn, in)
		Expect(err).ToNot(HaveOccurred())
		return out
	}
	echo := func(out netHTTPOutput) echoed {
		GinkgoHelper()
		Expect(out.Error).To(BeEmpty())
		var e echoed
		Expect(json.Unmarshal([]byte(out.Body), &e)).To(Succeed())
		return e
	}

	It("sends and receives every value of a repeated header", func() {
		out := call("do", netHTTPInput{Method: "GET", URL: url + "/echo",
			Header: http.Header{"X-Multi": {"a", "b"}}})
		Expect(out.Status).To(Equal("200 OK"))
		Expect(out.Header.Values("X-Multi")).To(Equal([]string{"one", "two"}))
		Expect(out.ContentLength).To(Equal(int64(len(out.Body))))
		Expect(echo(out)).To(Equal(echoed{Method: "GET", Multi: []string{"a", "b"}}))
	})

	It("posts a body the plugin made, through http.Post and the default transport", func() {
		out := call("post_json", netHTTPInput{URL: url + "/echo", Body: `{"a":1}`})
		Expect(echo(out)).To(Equal(echoed{Method: "POST", ContentType: "application/json",
			ContentLength: 7, Body: `{"a":1}`}))
	})

	It("follows a 307 and sends the body again", func() {
		out := call("do", netHTTPInput{Method: "PUT", URL: url + "/redirect", Body: "again"})
		Expect(out.StatusCode).To(Equal(http.StatusOK))
		Expect(echo(out)).To(Equal(echoed{Method: "PUT", ContentLength: 5, Body: "again"}))
	})

	DescribeTable("sends the length of a body of unknown length",
		func(body string) {
			out := call("do", netHTTPInput{Method: "POST", URL: url + "/echo", Body: body, Opaque: true})
			Expect(echo(out)).To(Equal(echoed{Method: "POST", ContentLength: int64(len(body)), Body: body}))
		},
		Entry("with data", "unknown length"),
		Entry("when empty, as no body", ""),
	)

	It("keeps the host checks", func() {
		out := call("do", netHTTPInput{Method: "GET", URL: "http://not-allowed.invalid/"})
		Expect(out.Error).To(ContainSubstring(`host "not-allowed.invalid" is not allowed`))
	})

	DescribeTable("times out waiting for the headers",
		func(in netHTTPInput) {
			in.Method, in.URL = "GET", url+"/slow"
			start := time.Now()
			out := call("do", in)
			Expect(time.Since(start)).To(BeNumerically("<", 5*time.Second))
			Expect(out.Error).ToNot(BeEmpty())
			Expect(out.Deadline).To(BeTrue(), "errors.Is(err, context.DeadlineExceeded): "+out.Error)
		},
		Entry("with http.Client.Timeout", netHTTPInput{TimeoutMs: 200}),
		Entry("with a ctx deadline", netHTTPInput{DeadlineMs: 200}),
	)

	Describe("relaying a response body as a request body", func() {
		const first, rest = "first chunk,", " then the rest"

		var source, sink string

		BeforeEach(func() {
			received := make(chan struct{})
			mux := http.NewServeMux()
			mux.HandleFunc("/source", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(first+rest)))
				flushed(w, first)
				select {
				case <-received:
					flushed(w, rest)
				case <-time.After(5 * time.Second):
				}
			})
			mux.HandleFunc("/sink", func(w http.ResponseWriter, r *http.Request) {
				got := make([]byte, len(first))
				_, _ = io.ReadFull(r.Body, got)
				close(received)
				more, _ := io.ReadAll(r.Body)
				w.Header().Set("X-Content-Length", strconv.FormatInt(r.ContentLength, 10))
				_, _ = w.Write(append(got, more...))
			})
			srv := httptest.NewServer(mux)
			DeferCleanup(srv.Close)
			source, sink = srv.URL+"/source", srv.URL+"/sink"
		})

		DescribeTable("streams it through http.Client, with its Content-Length",
			func(in netHTTPInput) {
				in.URL, in.To = source, sink
				out := call("relay", in)
				Expect(out.Error).To(BeEmpty())
				Expect(out.Body).To(Equal(first + rest))
				Expect(out.Header.Get("X-Content-Length")).To(Equal(strconv.Itoa(len(first + rest))))
			},
			Entry("with a ctx deadline", netHTTPInput{DeadlineMs: 10000}),
			// http.Client wraps the response body when it has a Timeout
			Entry("with http.Client.Timeout", netHTTPInput{TimeoutMs: 10000}),
		)

		It("streams it through host.HTTPExecute", func() {
			out := call("relay_raw", netHTTPInput{URL: source, To: sink})
			Expect(out.Error).To(BeEmpty())
			Expect(out.Body).To(Equal(first + rest))
			Expect(out.Header.Get("X-Content-Length")).To(Equal(strconv.Itoa(len(first + rest))))
		})
	})
})
