package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Image input (feature image_input; Claude Code's pasted images).
//
// turn.submit takes image blocks in its input array: {type: "image",
// media_type, data} with the base64 bytes, or {type: "image", image_id}
// for an image sent before with input.image.upload. An inbound message is
// at most maxRequestBytes, so a client sends a larger image in chunks:
// input.image.upload {session_id, data, image_id?, last?} appends a chunk
// and, with last, checks and fits the image as Read does (PNG, JPEG, GIF
// or WebP; within 2000x2000 pixels and 5 MiB of base64). An uploaded
// image waits in memory for the turn.submit that names it.

// FeatureImageInput is advertised in runtime.capabilities.
const FeatureImageInput = "image_input"

// FeatureImageFiles: the images of a prompt are saved to files the model
// is told about, and the user_message item's images carry their "path"
// (docs/protocol/turns.md §8.1; Claude Code 2.1.347, D347-24).
const FeatureImageFiles = "image_files"

// FeatureImageErrors: a damaged image is taken with the prompt; its
// upload's result and its entry in the user_message item carry "error",
// and the model gets a text in its place (Claude Code 2.1.354, D354-64).
const FeatureImageErrors = "image_errors"

const (
	// maxInputImages is the most images of one prompt (the API's limit
	// of a request).
	maxInputImages = 100
	// maxImageUpload bounds the bytes of one uploaded image.
	maxImageUpload = 32 << 20
	// maxPendingUploads bounds the uploads of a session that no prompt
	// took yet; imageUploadTTL is how long one waits.
	maxPendingUploads = 32
	imageUploadTTL    = time.Hour
)

type uploadedImage struct {
	sessionID string
	raw       []byte // chunks so far (until done)
	image     turn.InputImage
	done      bool
	at        time.Time
}

type imageStore struct {
	mu  sync.Mutex
	all map[string]*uploadedImage
}

var inputImages = &imageStore{all: map[string]*uploadedImage{}}

func (st *imageStore) sweep(now time.Time) {
	for id, u := range st.all {
		if now.Sub(u.at) > imageUploadTTL {
			delete(st.all, id)
		}
	}
}

// add appends a chunk to an upload (a new one when id is ""), and with
// last checks and fits the image.
func (st *imageStore) add(sessionID, id string, chunk []byte, last bool) (*uploadedImage, string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	st.sweep(now)
	u := st.all[id]
	switch {
	case id == "":
		n := 0
		for _, o := range st.all {
			if o.sessionID == sessionID {
				n++
			}
		}
		if n >= maxPendingUploads {
			return nil, "", fmt.Errorf("too many images wait for a prompt (%d)", maxPendingUploads)
		}
		var b [12]byte
		_, _ = rand.Read(b[:])
		id = "img_" + hex.EncodeToString(b[:])
		u = &uploadedImage{sessionID: sessionID}
		st.all[id] = u
	case u == nil || u.sessionID != sessionID:
		return nil, "", errors.New("unknown image_id")
	case u.done:
		return nil, "", errors.New("this image is complete")
	}
	u.at = now
	if len(u.raw)+len(chunk) > maxImageUpload {
		delete(st.all, id)
		return nil, "", fmt.Errorf("the image is over %d MiB", maxImageUpload>>20)
	}
	u.raw = append(u.raw, chunk...)
	if !last {
		return u, id, nil
	}
	im, err := fitInputImage(u.raw)
	if err != nil {
		delete(st.all, id)
		return nil, "", err
	}
	u.image, u.raw, u.done = im, nil, true
	return u, id, nil
}

// take removes and returns a complete upload of the session.
func (st *imageStore) take(sessionID, id string) (turn.InputImage, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	u := st.all[id]
	if u == nil || u.sessionID != sessionID || !u.done {
		return turn.InputImage{}, false
	}
	delete(st.all, id)
	return u.image, true
}

// fitInputImage checks raw image bytes and fits them to the limits.
func fitInputImage(raw []byte) (turn.InputImage, error) {
	out, mediaType, err := builtin.FitInputImage(raw)
	if builtin.ImageUnusable(err) {
		// Claude Code 2.1.354 sends the prompt all the same, with a text
		// that says what is wrong with the image (D354-64).
		return turn.InputImage{MediaType: builtin.ImageMediaType(raw), Data: base64.StdEncoding.EncodeToString(raw), Error: err.Error()}, nil
	}
	if err != nil {
		return turn.InputImage{}, err
	}
	return turn.InputImage{MediaType: mediaType, Data: base64.StdEncoding.EncodeToString(out)}, nil
}

// inputImage is an image block of turn.submit's input.
type inputImage struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
	ImageID   string `json:"image_id"`
}

// resolveInputImages turns the image blocks of an input into the images
// of the turn: inline data is checked and fitted, an image_id takes its
// upload.
func resolveInputImages(sessionID string, blocks []inputImage) ([]turn.InputImage, *jsonrpc.Error) {
	if len(blocks) > maxInputImages {
		return nil, jsonrpc.InvalidParams(fmt.Sprintf("at most %d images in one prompt", maxInputImages))
	}
	var out []turn.InputImage
	for i, b := range blocks {
		if b.ImageID != "" {
			im, ok := inputImages.take(sessionID, b.ImageID)
			if !ok {
				return nil, jsonrpc.InvalidParams(fmt.Sprintf("image %d: unknown or incomplete image_id %q", i+1, b.ImageID))
			}
			out = append(out, im)
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(b.Data)
		if err != nil || len(raw) == 0 {
			return nil, jsonrpc.InvalidParams(fmt.Sprintf("image %d: data must be base64", i+1))
		}
		im, err := fitInputImage(raw)
		if err != nil {
			return nil, jsonrpc.InvalidParams(fmt.Sprintf("image %d: %v", i+1, err))
		}
		out = append(out, im)
	}
	return out, nil
}

// FeatureQuestionImages: interaction.answer of a question takes
// answer.images, image blocks as turn.submit's.
const FeatureQuestionImages = "question_images"

// resolveAnswerImages replaces the image blocks of a question answer by
// the checked and fitted images ({media_type, data}).
func resolveAnswerImages(sessionID string, answer json.RawMessage) (json.RawMessage, *jsonrpc.Error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(answer, &fields) != nil || len(fields["images"]) == 0 {
		return answer, nil
	}
	var blocks []inputImage
	if err := json.Unmarshal(fields["images"], &blocks); err != nil {
		return nil, jsonrpc.InvalidParams("answer.images must be a list of image blocks")
	}
	ims, rerr := resolveInputImages(sessionID, blocks)
	if rerr != nil {
		return nil, rerr
	}
	if len(ims) == 0 {
		delete(fields, "images")
	} else {
		b, _ := json.Marshal(ims)
		fields["images"] = b
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, jsonrpc.InvalidParams("answer: " + err.Error())
	}
	return out, nil
}

func inputImageRoutes(_ *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.InputImageUpload, Role: attachment.Controller, Session: SessionParam, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ImageID   string `json:"image_id"`
				Data      string `json:"data"`
				Last      bool   `json:"last"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			chunk, err := base64.StdEncoding.DecodeString(p.Data)
			if err != nil {
				return nil, jsonrpc.InvalidParams("data must be base64")
			}
			u, id, err := inputImages.add(p.SessionID, p.ImageID, chunk, p.Last)
			if err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			out := map[string]any{"image_id": id, "complete": u.done}
			if u.done {
				out["media_type"] = u.image.MediaType
				out["size"] = base64.StdEncoding.DecodedLen(len(u.image.Data))
				if u.image.Error != "" {
					out["error"] = u.image.Error
				}
			} else {
				out["received"] = len(u.raw)
			}
			return out, nil
		}},
	}
}

func init() {
	RegisterRoutes("input_images", inputImageRoutes)
	RegisterFeatures("mention_attachments", FeatureImageInput, FeatureImageFiles, FeatureImageErrors, FeatureQuestionImages)
}
