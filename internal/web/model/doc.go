// Package model holds what the console's operator endpoints answer, read from
// shared state when they are asked: whether work is piling up, what was
// refused, where one turn went, and whether this console is healthy. It knows
// nothing of HTTP; internal/web/controller asks it and internal/web/view writes
// the answer.
//
// The dashboard's read model is internal/web/dashboard, and the AI fleet answers
// for itself (internal/fleet).
package model
