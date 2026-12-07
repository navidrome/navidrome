package apiv1

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"io"
	"sync"

	"github.com/oapi-codegen/runtime"
)

// apiJSONCodec keeps encoding/json's rules but sends a nil slice as [], since API v1 arrays are never null.
type apiJSONCodec struct{}

var apiJSONOptions = json.JoinOptions(jsonv1.DefaultOptionsV1(), json.FormatNilSliceAsNull(false))

func (apiJSONCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v, apiJSONOptions) }

func (apiJSONCodec) MarshalWrite(w io.Writer, v any) error {
	return json.MarshalWrite(w, v, apiJSONOptions)
}

func (apiJSONCodec) Unmarshal(data []byte, v any) error { return jsonv1.Unmarshal(data, v) }

func (apiJSONCodec) UnmarshalRead(r io.Reader, v any) error { return jsonv1.NewDecoder(r).Decode(v) }

// useAPIJSONCodec is process-wide; API v1 is the only package with oapi-codegen generated code.
var useAPIJSONCodec = sync.OnceFunc(func() { runtime.SetJSONCodec(apiJSONCodec{}) })
