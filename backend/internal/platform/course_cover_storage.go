package platform

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tencentyun/cos-go-sdk-v5"
	"github.com/zood/video-manager/internal/config"
)

const (
	coverPrefix     = "platform/course-covers/"
	coverPath       = "/api/platform/course-covers/"
	coverMax        = 5 << 20
	coverConfigFile = "buckets.gcm"
	coverKeyFile    = "master.key"
	coverAAD        = "platform/course-covers/config-v1"
	maxCoverBuckets = 8
)

var (
	coverBucket     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,51}-[0-9]{5,20}$`)
	coverRegion     = regexp.MustCompile(`^[a-z]{2,4}-[a-z0-9][a-z0-9-]{0,38}$`)
	coverSecret     = regexp.MustCompile(`^[A-Za-z0-9_+/=-]{8,256}$`)
	errCoverStorage = errors.New("course cover storage unavailable")
	errCoverMissing = errors.New("course cover not found")
)

type coverCredentials struct {
	SecretID  string `json:"secretId"`
	SecretKey string `json:"secretKey"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
}

func (v coverCredentials) valid() bool {
	return len(v.Bucket) <= 63 && coverBucket.MatchString(v.Bucket) && coverRegion.MatchString(v.Region) &&
		coverSecret.MatchString(v.SecretID) && coverSecret.MatchString(v.SecretKey)
}
func (v coverCredentials) sameBucket(w coverCredentials) bool {
	return v.Bucket == w.Bucket && v.Region == w.Region
}

type coverObjects interface {
	put(context.Context, string, []byte, string) error
	get(context.Context, string) ([]byte, error)
}
type coverStorage struct {
	dir        string
	publicBase string
	server     coverCredentials
	open       func(coverCredentials) coverObjects
	writeMu    sync.Mutex
}

func (h *Handler) SetCourseCoverStorage(cfg *config.Config) {
	base := strings.TrimRight(cfg.CourseCoverPublicBaseURL, "/")
	if base == "" {
		base = "https://video-api.zood.work"
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || base != "https://"+u.Host {
		base = "" // Fail closed rather than issuing a malformed public link.
	}
	h.covers = &coverStorage{
		dir: cfg.CourseCoverStorageDir, publicBase: base, open: newCoverObjects,
		server: coverCredentials{cfg.COSSecretID, cfg.COSSecretKey, cfg.COSBucket, cfg.COSRegion},
	}
}

// Only compose the official COS endpoint from two validated DNS labels.
// AuthorizationTransport must never sign requests to a redirect destination.
type coverCOS struct{ client *cos.Client }

func newCoverObjects(v coverCredentials) coverObjects {
	endpoint := &url.URL{Scheme: "https", Host: v.Bucket + ".cos." + v.Region + ".myqcloud.com"}
	client := cos.NewClient(&cos.BaseURL{BucketURL: endpoint}, &http.Client{
		Transport:     &cos.AuthorizationTransport{SecretID: v.SecretID, SecretKey: v.SecretKey},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       12 * time.Second,
	})
	client.Conf.RetryOpt.AutoSwitchHost = false
	client.Conf.RetryOpt.Count = 1
	return coverCOS{client}
}
func (b coverCOS) put(ctx context.Context, file string, body []byte, mime string) error {
	_, err := b.client.Object.Put(ctx, coverPrefix+file, bytes.NewReader(body), &cos.ObjectPutOptions{
		ObjectPutHeaderOptions: &cos.ObjectPutHeaderOptions{ContentType: mime},
	})
	return err
}
func (b coverCOS) get(ctx context.Context, file string) ([]byte, error) {
	resp, err := b.client.Object.Get(ctx, coverPrefix+file, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return nil, errCoverMissing
		}
		return nil, errCoverStorage
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, coverMax+1))
	if err != nil || len(raw) > coverMax || resp.StatusCode != http.StatusOK {
		return nil, errCoverStorage
	}
	return raw, nil
}

// Write through a private temp file in the target directory. The master key
// must never replace an existing key, even during simultaneous first use.
func (s *coverStorage) persist(name string, raw []byte) error {
	f, err := os.CreateTemp(s.dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	dest := filepath.Join(s.dir, name)
	if name == coverKeyFile {
		return os.Link(f.Name(), dest)
	}
	return os.Rename(f.Name(), dest)
}
func (s *coverStorage) readPrivate(name string) ([]byte, error) {
	dir, err := os.Lstat(s.dir)
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return nil, errCoverStorage
	}
	path := filepath.Join(s.dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 16384 {
		return nil, errCoverStorage
	}
	return os.ReadFile(path)
}
func (s *coverStorage) cipher(create bool) (cipher.AEAD, error) {
	key, err := s.readPrivate(coverKeyFile)
	if create && errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		if err = s.persist(coverKeyFile, key); errors.Is(err, os.ErrExist) {
			key, err = s.readPrivate(coverKeyFile)
		}
	}
	if err != nil || len(key) != 32 {
		return nil, errCoverStorage
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (s *coverStorage) load() ([]coverCredentials, error) {
	raw, err := s.readPrivate(coverConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g, err := s.cipher(false)
	if err != nil || len(raw) < g.NonceSize()+g.Overhead() {
		return nil, errCoverStorage
	}
	n := g.NonceSize()
	data, err := g.Open(nil, raw[:n], raw[n:], []byte(coverAAD))
	if err != nil {
		return nil, errCoverStorage
	}
	var buckets []coverCredentials
	if json.Unmarshal(data, &buckets) != nil || len(buckets) == 0 || len(buckets) > maxCoverBuckets {
		return nil, errCoverStorage
	}
	for _, v := range buckets {
		if !v.valid() {
			return nil, errCoverStorage
		}
	}
	return buckets, nil
}
func (s *coverStorage) save(buckets []coverCredentials) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	g, err := s.cipher(true)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(buckets)
	if err != nil {
		return err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	return s.persist(coverConfigFile, g.Seal(nonce, nonce, raw, []byte(coverAAD)))
}

// The first entry receives new uploads. Keep previous destinations for old
// image URLs, but retire old credentials on rotation for the same destination.
func (s *coverStorage) destinations() ([]coverCredentials, string, error) {
	all, err := s.load()
	if err != nil {
		return nil, "none", err
	}
	source := "none"
	if len(all) > 0 {
		source = "admin"
	}
	if s.server.valid() {
		if len(all) == 0 {
			source = "server"
		}
		for _, v := range all {
			if v.sameBucket(s.server) {
				return all, source, nil
			}
		}
		all = append(all, s.server)
	}
	return all, source, nil
}
