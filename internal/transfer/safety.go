package transfer

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var execExtensions = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".ps1": true,
	".sh": true, ".app": true, ".msi": true, ".dmg": true,
	".vbs": true, ".jar": true, ".com": true, ".scr": true,
}

// IsExecutableExt reports whether path has an executable or script extension.
func IsExecutableExt(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return execExtensions[ext]
}

// SanitizeRelPath validates and cleans a relative file/tar path, rejecting traversal or absolute paths.
func SanitizeRelPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("empty relative path")
	}
	norm := strings.ReplaceAll(raw, `\`, `/`)
	if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return "", fmt.Errorf("absolute path not allowed: %q", raw)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal not allowed: %q", raw)
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("invalid relative path: %q", raw)
	}
	return cleaned, nil
}

func sanitizeFolderSegment(name string) string {
	s := strings.TrimSpace(name)
	replacer := strings.NewReplacer(`<`, `_`, `>`, `_`, `:`, `_`, `"`, `_`, `/`, `_`, `\`, `_`, `|`, `_`, `?`, `_`, `*`, `_`)
	s = replacer.Replace(s)
	s = strings.Trim(s, ". ")
	if s == "" || s == "." || s == ".." {
		return "Peer"
	}
	return s
}

// SafeDestPath resolves a unique non-overwriting destination path strictly inside baseDir.
func SafeDestPath(baseDir, senderFolder, relPath string) (string, error) {
	cleanRel, err := SanitizeRelPath(relPath)
	if err != nil {
		return "", err
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	senderSeg := sanitizeFolderSegment(senderFolder)
	joined := filepath.Join(absBase, senderSeg, filepath.FromSlash(cleanRel))
	absDest, err := filepath.Abs(joined)
	if err != nil {
		return "", err
	}
	relCheck, err := filepath.Rel(absBase, absDest)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", fmt.Errorf("destination escapes base directory: %q", relPath)
	}

	if _, err := os.Stat(absDest); errors.Is(err, os.ErrNotExist) {
		return absDest, nil
	}

	dir := filepath.Dir(absDest)
	base := filepath.Base(absDest)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 10000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", errors.New("too many duplicate filenames")
}

// StagePayload copies a file or tars a folder into outboxDir so offline queues survive source deletion.
func StagePayload(outboxDir, transferID, srcPath string) (stagedPath string, isFolder bool, size int64, sha256Hex string, err error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", false, 0, "", err
	}
	if err := os.MkdirAll(outboxDir, 0o755); err != nil {
		return "", false, 0, "", err
	}

	isFolder = info.IsDir()
	ext := ".bin"
	if isFolder {
		ext = ".tar"
	}
	stagedPath = filepath.Join(outboxDir, transferID+ext)

	out, err := os.Create(stagedPath)
	if err != nil {
		return "", false, 0, "", err
	}
	defer func() {
		if err != nil {
			_ = out.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	h := sha256.New()
	mw := io.MultiWriter(out, h)

	if !isFolder {
		in, openErr := os.Open(srcPath)
		if openErr != nil {
			err = openErr
			return "", false, 0, "", err
		}
		n, copyErr := io.Copy(mw, in)
		_ = in.Close()
		if copyErr != nil {
			err = copyErr
			return "", false, 0, "", err
		}
		size = n
	} else {
		tw := tar.NewWriter(mw)
		walkErr := filepath.Walk(srcPath, func(p string, fi os.FileInfo, wErr error) error {
			if wErr != nil {
				return wErr
			}
			rel, rErr := filepath.Rel(srcPath, p)
			if rErr != nil {
				return rErr
			}
			if rel == "." {
				return nil
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			hdr, hErr := tar.FileInfoHeader(fi, "")
			if hErr != nil {
				return hErr
			}
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if fi.Mode().IsRegular() {
				f, fErr := os.Open(p)
				if fErr != nil {
					return fErr
				}
				_, cErr := io.Copy(tw, f)
				_ = f.Close()
				return cErr
			}
			return nil
		})
		if walkErr != nil {
			err = walkErr
			return "", false, 0, "", err
		}
		if closeErr := tw.Close(); closeErr != nil {
			err = closeErr
			return "", false, 0, "", err
		}
		if st, sErr := out.Stat(); sErr == nil {
			size = st.Size()
		}
	}

	if closeErr := out.Close(); closeErr != nil {
		err = closeErr
		return "", false, 0, "", err
	}
	return stagedPath, isFolder, size, hex.EncodeToString(h.Sum(nil)), nil
}

// CleanupStaged removes a staged payload file if present.
func CleanupStaged(stagedPath string) error {
	if strings.TrimSpace(stagedPath) == "" {
		return nil
	}
	err := os.Remove(stagedPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
