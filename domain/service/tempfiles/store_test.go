package tempfiles

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/errors"
	"github.com/stretchr/testify/require"
)

func TestResumeAndSeal(t *testing.T) {
	c := config.TempFilesConfig{StorageRoot: t.TempDir(), ChunkBytes: 4, UploadTTLHours: 24}
	s, err := Open(c)
	require.NoError(t, err)
	in := Input{Key: "first", Name: "a.PDF", Purpose: "pdf_to_image", Size: 6, Retention: "ttl", TTL: 600}
	f, err := s.Create(10, "request", in)
	require.NoError(t, err)
	digest := func(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
	valid := func() error { return nil }
	_, err = s.Append(11, f.ID, "bytes 0-3/6", digest("part"), "", strings.NewReader("part"), valid)
	require.ErrorIs(t, err, errors.ErrNotFound)
	for _, hdr := range []string{"bytes 1-4/6", "bytes 0-3/5", "bytes 0-2/6", "bytes 0-3/6x"} {
		_, err = s.Append(10, f.ID, hdr, digest("part"), "", strings.NewReader("part"), valid)
		require.ErrorIs(t, err, errors.ErrInvalid)
	}
	_, err = s.Append(10, f.ID, "bytes 0-3/6", "bad", "", strings.NewReader("part"), valid)
	require.Error(t, err)
	_, err = s.Append(10, f.ID, "bytes 0-3/6", digest("part"), "", strings.NewReader("part"), func() error { return errors.ErrUnauthorized })
	require.ErrorIs(t, err, errors.ErrUnauthorized)
	got, err := s.Get(10, f.ID)
	require.NoError(t, err)
	require.Zero(t, got.Offset)
	for i := 0; i < 2; i++ {
		got, err = s.Append(10, f.ID, "bytes 0-3/6", digest("part"), "", strings.NewReader("part"), valid)
		require.NoError(t, err)
		require.EqualValues(t, 4, got.Offset)
	}
	s, err = Open(c)
	require.NoError(t, err)
	got, err = s.Create(10, "request", in)
	require.NoError(t, err)
	require.Equal(t, got.ID, f.ID)
	require.EqualValues(t, 4, got.Offset)
	_, err = s.Append(10, f.ID, "bytes 4-5/6", digest("2!"), digest("fake"), strings.NewReader("2!"), valid)
	require.Error(t, err)
	_, err = s.Pin(10, f.ID, in.Purpose, true)
	require.Error(t, err)
	got, err = s.Append(10, f.ID, "bytes 4-5/6", digest("2!"), digest("part2!"), strings.NewReader("2!"), valid)
	require.NoError(t, err)
	require.Equal(t, digest("part2!"), got.Digest)
	require.FileExists(t, s.Dir(got)+"/content.pdf")
	_, err = s.Pin(10, f.ID, "other", true)
	require.ErrorIs(t, err, errors.ErrNotFound)
	require.ErrorIs(t, s.Delete(11, f.ID), errors.ErrNotFound)
	require.NoError(t, s.Clean(time.Now().Add(time.Hour)))
	_, err = s.Get(10, f.ID)
	require.ErrorIs(t, err, errors.ErrNotFound)
}

func TestDeleteOnlyAfterLastUse(t *testing.T) {
	s, err := Open(config.TempFilesConfig{StorageRoot: t.TempDir(), ChunkBytes: 4, UploadTTLHours: 24})
	require.NoError(t, err)
	in := Input{Key: "first", Name: "a.pdf", Purpose: "pdf_to_image", Size: 1, Retention: "after_use", TTL: 300}
	f, err := s.Create(1, "request", in)
	require.NoError(t, err)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("x")))
	_, err = s.Append(1, f.ID, "bytes 0-0/1", digest, digest, strings.NewReader("x"), func() error { return nil })
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		_, err = s.Pin(1, f.ID, in.Purpose, true)
		require.NoError(t, err)
	}
	require.NoError(t, s.Release(f.ID, true, true))
	require.NoError(t, s.Clean(time.Now().Add(time.Hour)))
	require.Error(t, s.Delete(1, f.ID))
	_, err = s.Pin(1, f.ID, in.Purpose, false)
	require.NoError(t, err)
	require.NoError(t, s.Release(f.ID, true, true))
	_, err = s.Get(1, f.ID)
	require.ErrorIs(t, err, errors.ErrNotFound)
	require.DirExists(t, s.Dir(f))
	require.NoError(t, s.Release(f.ID, false, false))
	require.NoDirExists(t, s.Dir(f))
}
