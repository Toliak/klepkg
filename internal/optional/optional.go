package optional

// Optional is a value that may or may not be present. It replaces nil-able
// pointers outside constructors.
type Optional[T any] struct {
	value   T
	present bool
}

func Some[T any](value T) Optional[T] {
	return Optional[T]{value: value, present: true}
}

func None[T any]() Optional[T] {
	return Optional[T]{}
}

func (o Optional[T]) IsPresent() bool {
	return o.present
}

// Value returns the contained value. Callers must check IsPresent first.
func (o Optional[T]) Value() T {
	if !o.present {
		panic("optional: Value called on None")
	}
	return o.value
}

func (o Optional[T]) OrElse(fallback T) T {
	if !o.present {
		return fallback
	}
	return o.value
}

func Map[In, Out any](o Optional[In], fn func(In) Out) Optional[Out] {
	if !o.present {
		return None[Out]()
	}
	return Some(fn(o.value))
}
