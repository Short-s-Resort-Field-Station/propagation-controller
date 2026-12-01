// Package fault is how the domain packages refuse a request: each declares
// named kinds of refusal (irrigation.ErrUnknownZone, auth.ErrInvalid, ...) in
// one of three classes, and returns them through Refuse with a message
// written for the person at the screen. The HTTP layer maps the class to a
// status once; anything that is not a refusal is a failure (500).
package fault

import (
	"errors"
	"fmt"
)

// Class is what kind of answer a refusal gets.
type Class int

const (
	Invalid  Class = iota + 1 // the request is wrong as given (400)
	NotFound                  // it names something that does not exist (404)
	Conflict                  // it clashes with the current state (409)
)

// Kind is a named kind of refusal; packages declare theirs as variables and
// callers test for them with errors.Is.
type Kind struct {
	name  string
	class Class
}

// NewKind declares a kind of refusal in a class.
func NewKind(class Class, name string) *Kind { return &Kind{name: name, class: class} }

func (k *Kind) Error() string { return k.name }

type refusal struct {
	kind *Kind
	msg  string
}

func (r *refusal) Error() string { return r.msg }
func (r *refusal) Unwrap() error { return r.kind }

// Refuse is a refusal of kind k with a formatted message.
func Refuse(k *Kind, format string, a ...any) error {
	return &refusal{kind: k, msg: fmt.Sprintf(format, a...)}
}

// ClassOf is err's refusal class, or 0 if err is not a refusal.
func ClassOf(err error) Class {
	var k *Kind
	if errors.As(err, &k) {
		return k.class
	}
	return 0
}
