//go:build !wasip1

package host

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type closeRecorder struct {
	io.Reader
	closes int
}

func (c *closeRecorder) Close() error {
	c.closes++
	return nil
}

// openRows serves stream as the QueryRows result of a query used only by this test.
func openRows(t *testing.T, columns []string, stream []byte) (*SQLiteRows, *closeRecorder) {
	t.Helper()
	rc := &closeRecorder{Reader: bytes.NewReader(stream)}
	SQLiteMock.On("QueryRows", t.Name(), []any(nil)).Return(columns, rc, nil).Once()
	rows, err := SQLiteOpenRows(t.Name(), nil)
	require.NoError(t, err)
	return rows, rc
}

// typedRow holds 1, 2.5, "hé", NULL, x'0102', true and false.
var typedRow = []byte{
	1, 1, 0, 0, 0, 0, 0, 0, 0,
	2, 0, 0, 0, 0, 0, 0, 4, 0x40,
	3, 3, 0, 0, 0, 'h', 0xc3, 0xa9,
	0,
	4, 2, 0, 0, 0, 1, 2,
	5, 1,
	5, 0,
}

var typedColumns = []string{"i", "r", "t", "n", "b", "yes", "no"}

func TestSQLiteRowsDecodesEveryType(t *testing.T) {
	rows, _ := openRows(t, typedColumns, typedRow)

	assert.Equal(t, typedColumns, rows.Columns())
	require.True(t, rows.Next())
	assert.Equal(t, []any{int64(1), 2.5, "hé", nil, []byte{1, 2}, true, false}, rows.Values())
	assert.False(t, rows.Next())
	assert.NoError(t, rows.Err())
}

func TestSQLiteRowsReadsRowsInOrder(t *testing.T) {
	rows, _ := openRows(t, []string{"x"}, []byte{
		1, 7, 0, 0, 0, 0, 0, 0, 0,
		1, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	})

	var got []int64
	for rows.Next() {
		var x int64
		require.NoError(t, rows.Scan(&x))
		got = append(got, x)
	}
	assert.NoError(t, rows.Err())
	assert.Equal(t, []int64{7, -1}, got)
}

func TestSQLiteRowsScansIntoEachDestination(t *testing.T) {
	rows, _ := openRows(t, typedColumns, typedRow)
	require.True(t, rows.Next())

	var (
		i       int
		r       float64
		s       string
		n       any
		b       []byte
		yes, no bool
	)
	require.NoError(t, rows.Scan(&i, &r, &s, &n, &b, &yes, &no))
	assert.Equal(t, 1, i)
	assert.Equal(t, 2.5, r)
	assert.Equal(t, "hé", s)
	assert.Nil(t, n)
	assert.Equal(t, []byte{1, 2}, b)
	assert.True(t, yes)
	assert.False(t, no)
}

func TestSQLiteRowsRefusesNullOutsideAny(t *testing.T) {
	rows, _ := openRows(t, []string{"n"}, []byte{0})
	require.True(t, rows.Next())

	var s string
	assert.ErrorContains(t, rows.Scan(&s), "converting NULL to *string is unsupported")
	var x int64
	assert.ErrorContains(t, rows.Scan(&x), "converting NULL to *int64 is unsupported")
}

func TestSQLiteRowsRefusesMismatchedTypes(t *testing.T) {
	rows, _ := openRows(t, []string{"t"}, []byte{3, 1, 0, 0, 0, 'x'})
	require.True(t, rows.Next())

	var x int64
	assert.ErrorContains(t, rows.Scan(&x), "cannot scan string into *int64")
}

func TestSQLiteRowsEmptyResult(t *testing.T) {
	rows, _ := openRows(t, []string{"x"}, nil)

	assert.False(t, rows.Next())
	assert.NoError(t, rows.Err())
}

func TestSQLiteRowsTruncatedStream(t *testing.T) {
	for name, stream := range map[string][]byte{
		"inside a value":          {1, 7, 0, 0},
		"inside a length":         {3, 5, 0},
		"inside text":             {3, 5, 0, 0, 0, 'a', 'b'},
		"between values of a row": {1, 7, 0, 0, 0, 0, 0, 0, 0},
		"after a value type":      {5},
	} {
		t.Run(name, func(t *testing.T) {
			rows, _ := openRows(t, []string{"a", "b"}, stream)

			assert.False(t, rows.Next())
			assert.ErrorIs(t, rows.Err(), io.ErrUnexpectedEOF)
		})
	}
}

func TestSQLiteRowsUnknownType(t *testing.T) {
	rows, _ := openRows(t, []string{"x"}, []byte{9})

	assert.False(t, rows.Next())
	assert.ErrorContains(t, rows.Err(), "unknown value type 9")
}

func TestSQLiteRowsCloseClosesTheStreamOnce(t *testing.T) {
	rows, rc := openRows(t, []string{"x"}, []byte{0, 0})

	require.NoError(t, rows.Close())
	require.NoError(t, rows.Close())
	assert.Equal(t, 1, rc.closes)
	assert.False(t, rows.Next())
}
