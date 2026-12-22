package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Image files of a prompt (Claude Code 2.1.347, D347-24; live 2.1.351,
// docs/cc-parity/captures/cc-2.1.351/probe-tui/NOTES.md). Every image
// sent with a prompt is also saved to a file whose path the model gets,
// so that tools and subagents can open it:
//
//   - a prompt that starts a turn: <temp dir>/sxh-<uid>/<project>/<session>/images/<N>.<ext>,
//     N the number of its [Image #N] chip (Claude Code:
//     <temp dir>/claude-<uid>/…/images/<N>.png), and the prompt's
//     message ends with one "[Image: source: <path>]" block per image;
//   - a prompt taken while the model works (mid-turn):
//     <session>/tool-results/image-<sha256>.<ext> in the session's
//     project folder, and a mid-conversation system message after the
//     prompt gives the paths (agent.ImagesSavedNote).
//
// An image that cannot be saved goes without a path (Claude Code logs
// "Failed to save an image for a message:").

var imageChipRE = regexp.MustCompile(`\[Image #(\d+)\]`)

// imageFileExt is the file extension of an image media type.
func imageFileExt(mediaType string) string {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(strings.SplitN(mediaType, ";", 2)[0])), "image/")
	switch ext {
	case "jpeg":
		return "jpg"
	case "png", "gif", "webp", "jpg":
		return ext
	}
	return "png"
}

// saveInputImages saves the images of t's input to files and records
// their paths in t's metadata. midTurn: t is taken by a running turn.
func (s *Services) saveInputImages(ctx context.Context, sess *session.Session, t *turn.Turn, midTurn bool) {
	images := t.InputImages()
	if len(images) == 0 || sess == nil {
		return
	}
	var nums []int
	for _, m := range imageChipRE.FindAllStringSubmatch(t.Input, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			nums = append(nums, n)
		}
	}
	// The project folder's name, as under projects/ (Claude Code: the
	// same name under its temporary folder).
	project := filepath.Base(sxhhome.For(s.cfg.DataDir).ProjectNamed(sess.WorkspacePath, s.ProjectDirName(ctx, sess)))
	changed := false
	for i := range images {
		if images[i].Path != "" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(images[i].Data)
		if err != nil || len(data) == 0 {
			continue
		}
		ext := imageFileExt(images[i].MediaType)
		var path string
		if midTurn {
			sum := sha256.Sum256(data)
			path = filepath.Join(s.NamedToolResultsDir(ctx, sess), "image-"+hex.EncodeToString(sum[:])+"."+ext)
		} else {
			n := i + 1
			if len(nums) == len(images) {
				n = nums[i]
			}
			path = filepath.Join(os.TempDir(), fmt.Sprintf("sxh-%d", os.Getuid()), project, sess.ID, "images", strconv.Itoa(n)+"."+ext)
		}
		if err := writeImageFile(path, data); err != nil {
			s.log.Warn("Failed to save an image for a message:", "session", sess.ID, "err", err)
			continue
		}
		images[i].Path = path
		if images[i].Error != "" {
			images[i].Data = "" // the model never gets it
		}
		changed = true
	}
	if changed {
		b, _ := json.Marshal(images)
		t.Metadata[turn.MetaInputImages] = string(b)
	}
}

// writeImageFile writes data to path unless a file with the same bytes
// is there already.
func writeImageFile(path string, data []byte) error {
	if b, err := os.ReadFile(path); err == nil && string(b) == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
