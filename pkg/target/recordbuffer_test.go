package target

import (
	"bufio"
	"bytes"
	"fmt"
	"testing"
)

func TestRecordBufferMatchesBufferedWriter(t *testing.T) {
	const pathLimit = 70000
	const suffix = " 1 100\n"
	lengths := make([]int, 1000)
	wireSize := 0
	for i := range lengths {
		lengths[i] = (i * 7919) % pathLimit
		wireSize += lengths[i] + len(suffix)
	}
	record := bytes.Repeat([]byte{'x'}, pathLimit+len(suffix))
	padding := bytes.Repeat([]byte{'x'}, len(suffix))
	var want, got bytes.Buffer
	want.Grow(wireSize)
	got.Grow(wireSize)
	for _, size := range []int{0, 1, 4096, 65536} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			want.Reset()
			got.Reset()
			original := bufio.NewWriterSize(&want, size)
			recovered := newRecordBuffer(size)
			for _, length := range lengths {
				// Include records larger than either configured buffer.
				line := record[:length+len(suffix)]
				copy(line[length:], suffix)
				if _, err := original.Write(line); err != nil {
					t.Fatal(err)
				}
				if recovered.Buffered() > 0 && !recovered.fits(len(line)) {
					if r := recovered.flush(&got); r.err != nil {
						t.Fatal(r.err)
					}
				}
				recovered.appendRecord(line)
				copy(line[length:], padding)
				if recovered.Buffered() >= recovered.size {
					if r := recovered.flush(&got); r.err != nil {
						t.Fatal(r.err)
					}
				}
			}
			if err := original.Flush(); err != nil {
				t.Fatal(err)
			}
			if r := recovered.flush(&got); r.err != nil {
				t.Fatal(r.err)
			}
			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Fatal("healthy wire output differs from bufio.Writer")
			}
		})
	}
}
