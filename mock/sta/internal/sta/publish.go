package sta

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

type File struct {
	Name        string
	ContentType string
	Body        []byte
	ModTime     time.Time
}

func (s *Service) ParticipantPEM(ctx context.Context, ispb string) (File, error) {
	if !ValidISPB(ispb) {
		return File{}, failf(KindInvalid, "ISPB must have 8 digits")
	}
	scope, active, err := s.scope(ctx, func(c Certificate) bool { return c.ISPB == ispb })
	if err != nil {
		return File{}, err
	}
	if len(scope) == 0 {
		return File{}, failf(KindNotFound, "no certificates for %s", ispb)
	}
	return pemFile(ispb+".pem", scope, active), nil
}

func (s *Service) BacenPEM(ctx context.Context) (File, error) {
	scope, active, err := s.scope(ctx, func(c Certificate) bool { return c.ISPB == BacenISPB })
	if err != nil {
		return File{}, err
	}
	return pemFile("bacen.pem", scope, active), nil
}

func (s *Service) ActiveZip(ctx context.Context, code string) (File, error) {
	if code != "" && !ValidFileCode(code) {
		return File{}, failf(KindInvalid, "unknown file code %q", code)
	}
	scope, active, err := s.scope(ctx, func(c Certificate) bool { return code == "" || c.FileCode == code })
	if err != nil {
		return File{}, err
	}
	return zipFile("ativados.zip", scope, active)
}

func (s *Service) QRCodeZip(ctx context.Context) (File, error) {
	scope, active, err := s.scope(ctx, func(c Certificate) bool { return c.FileCode == CodeQRCode && c.ISPB != BacenISPB })
	if err != nil {
		return File{}, err
	}
	name := "certqrc.zip"
	if s.cfg.Env == "t" {
		name = "certqrc-h.zip"
	}
	return zipFile(name, scope, active)
}

func (s *Service) scope(ctx context.Context, in func(Certificate) bool) (scope, active []Certificate, err error) {
	all, err := s.store.ListCertificates(ctx)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(all, func(a, b Certificate) int { return strings.Compare(a.Serial, b.Serial) })
	for _, c := range all {
		if !in(c) {
			continue
		}
		scope = append(scope, c)
		if c.Status == StatusActive {
			active = append(active, c)
		}
	}
	return scope, active, nil
}

func modTime(scope []Certificate) time.Time {
	var latest time.Time
	for _, c := range scope {
		if c.ChangedAt.After(latest) {
			latest = c.ChangedAt
		}
	}
	return latest.UTC().Truncate(time.Second)
}

func pemFile(name string, scope, active []Certificate) File {
	var buf bytes.Buffer
	for _, c := range active {
		buf.WriteString(c.PEM)
	}
	return File{Name: name, ContentType: "application/x-pem-file", Body: buf.Bytes(), ModTime: modTime(scope)}
}

func zipFile(name string, scope, active []Certificate) (File, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, c := range active {
		w, err := zw.Create(fmt.Sprintf("%s-%s-%s.pem", c.ISPB, c.FileCode, c.Serial))
		if err != nil {
			return File{}, err
		}
		if _, err := w.Write([]byte(c.PEM)); err != nil {
			return File{}, err
		}
	}
	if err := zw.Close(); err != nil {
		return File{}, err
	}
	return File{Name: name, ContentType: "application/zip", Body: buf.Bytes(), ModTime: modTime(scope)}, nil
}
