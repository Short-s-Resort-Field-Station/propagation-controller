package devices

import "context"

// The requester is the signed-in person a command is carried out for (a
// username, or "Rack Console" for the on-unit kiosk). It rides on the
// context, next to the screen label each command already carries as its
// actor: the API's auth middleware puts it there, and every layer between
// the request and the relay (lighting, the irrigation engine, the safety
// supervisor) passes the context down unchanged. Work nobody asked for
// (schedules, the supervisor's own rules, timeouts, startup and shutdown)
// runs on a context without one, so it records no person.

type requesterKey struct{}

// WithRequester returns ctx carrying the person a command is for. An empty
// name returns ctx unchanged.
func WithRequester(ctx context.Context, person string) context.Context {
	if person == "" {
		return ctx
	}
	return context.WithValue(ctx, requesterKey{}, person)
}

// RequesterFrom is the person ctx carries, or "" when nobody asked.
func RequesterFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	p, _ := ctx.Value(requesterKey{}).(string)
	return p
}
