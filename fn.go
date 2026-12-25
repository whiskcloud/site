package main

import (
	"maps"
	"slices"
)

func mapOf[T, U any](xs []T, f func(T) U) []U {
	return slices.AppendSeq(make([]U, 0, len(xs)), func(yield func(U) bool) {
		for _, x := range xs {
			if !yield(f(x)) {
				return
			}
		}
	})
}

func filter[T any](xs []T, keep func(T) bool) []T {
	return slices.AppendSeq(make([]T, 0, len(xs)), func(yield func(T) bool) {
		for _, x := range xs {
			if keep(x) && !yield(x) {
				return
			}
		}
	})
}

func keepMap[T, U any](xs []T, f func(T) (U, bool)) []U {
	return slices.AppendSeq(make([]U, 0, len(xs)), func(yield func(U) bool) {
		for _, x := range xs {
			if y, ok := f(x); ok && !yield(y) {
				return
			}
		}
	})
}

func some[T any](xs []T, ok func(T) bool) bool {
	for _, x := range xs {
		if ok(x) {
			return true
		}
	}
	return false
}

func find[T any](xs []T, ok func(T) bool) (T, bool) {
	for _, x := range xs {
		if ok(x) {
			return x, true
		}
	}
	var zero T
	return zero, false
}

func uniq[T comparable](xs []T) []T {
	first := maps.Collect(func(yield func(T, int) bool) {
		for i, x := range slices.Backward(xs) {
			if !yield(x, i) {
				return
			}
		}
	})
	return slices.AppendSeq(make([]T, 0, len(xs)), func(yield func(T) bool) {
		for i, x := range xs {
			if first[x] == i && !yield(x) {
				return
			}
		}
	})
}

func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}

func withMark(query string) string {
	if query == "" {
		return ""
	}
	return "?" + query
}

func given(s string) bool { return s != "" }
