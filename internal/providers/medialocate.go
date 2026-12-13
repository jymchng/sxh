package providers

import "context"

// MediaLocator is implemented by an adapter that can tell which picture
// or document of a request a located MediaRefusal names. The indexes of
// a refusal count the messages as the adapter sent them, which only it
// knows; the answer is the ordinal of the block among the request's
// pictures and documents, in message order (ImageBlock, and the image
// and document parts of a ToolResultBlock).
type MediaLocator interface {
	LocateMedia(ctx context.Context, req Request, r MediaRefusal) (ordinal int, ok bool)
}
