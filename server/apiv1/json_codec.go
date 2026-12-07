package apiv1

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"sync"
	"time"

	"github.com/oapi-codegen/runtime"
)

// apiJSONCodec keeps encoding/json's rules but sends a nil slice as [], since API v1 arrays are never null,
// and every time as RFC 3339 UTC in whole seconds.
type apiJSONCodec struct{}

var apiJSONOptions = json.JoinOptions(jsonv1.DefaultOptionsV1(), json.FormatNilSliceAsNull(false),
	json.WithMarshalers(json.MarshalToFunc(func(enc *jsontext.Encoder, t time.Time) error {
		return enc.WriteToken(jsontext.String(t.UTC().Truncate(time.Second).Format(time.RFC3339)))
	})))

func (apiJSONCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v, apiJSONOptions) }

func (apiJSONCodec) MarshalWrite(w io.Writer, v any) error {
	return json.MarshalWrite(w, v, apiJSONOptions)
}

func (apiJSONCodec) Unmarshal(data []byte, v any) error { return jsonv1.Unmarshal(data, v) }

func (apiJSONCodec) UnmarshalRead(r io.Reader, v any) error { return jsonv1.NewDecoder(r).Decode(v) }

// useAPIJSONCodec is process-wide; API v1 is the only package with oapi-codegen generated code.
var useAPIJSONCodec = sync.OnceFunc(func() { runtime.SetJSONCodec(apiJSONCodec{}) })
