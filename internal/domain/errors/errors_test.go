package errors

import (
	stderrors "errors"
	"strings"
	"testing"
)

func TestConstructorsAndHelpers(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		code Code
	}{
		{"InvalidArgument", InvalidArgument(ReasonInvalidAgentID, "bad id"), CodeInvalidArgument},
		{"NotFound", NotFound(ReasonAgentNotFound, "missing"), CodeNotFound},
		{"AlreadyExists", AlreadyExists(ReasonAgentExists, "exists"), CodeAlreadyExists},
		{"Aborted", Aborted(ReasonStaleVersion, "stale"), CodeAborted},
		{"FailedPrecondition", FailedPrecondition(ReasonFailedPrecondition, "precond"), CodeFailedPrecondition},
		{"ResourceExhausted", ResourceExhausted(ReasonVersionLimit, "limit"), CodeResourceExhausted},
		{"DataLoss", DataLoss(ReasonDataCorrupt, "corrupt"), CodeDataLoss},
		{"Unavailable", Unavailable(ReasonStorageUnavailable, "down"), CodeUnavailable},
		{"Internal", Internal(ReasonInternal, "boom"), CodeInternal},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CodeOf(tc.err); got != tc.code {
				t.Fatalf("CodeOf() = %q, want %q", got, tc.code)
			}
			if !IsCode(tc.err, tc.code) {
				t.Fatalf("IsCode(%q) = false, want true", tc.code)
			}
			if IsCode(tc.err, CodeInternal) && tc.code != CodeInternal {
				t.Fatalf("IsCode(CodeInternal) = true for %q", tc.code)
			}
			if ReasonOf(tc.err) != tc.err.Reason {
				t.Fatalf("ReasonOf() = %q, want %q", ReasonOf(tc.err), tc.err.Reason)
			}
			if !strings.Contains(tc.err.Error(), string(tc.code)) || !strings.Contains(tc.err.Error(), tc.err.Reason) {
				t.Fatalf("Error() = %q missing code or reason", tc.err.Error())
			}
		})
	}
}

func TestWrapAndUnwrap(t *testing.T) {
	cause := stderrors.New("pg connection refused")
	wrapped := Wrap(CodeUnavailable, ReasonStorageUnavailable, "Registry storage unavailable", cause)

	if !stderrors.Is(wrapped, cause) {
		t.Fatal("errors.Is failed to match wrapped cause")
	}
	if CodeOf(wrapped) != CodeUnavailable {
		t.Fatalf("CodeOf(wrapped) = %q, want %q", CodeOf(wrapped), CodeUnavailable)
	}
	if ReasonOf(wrapped) != ReasonStorageUnavailable {
		t.Fatalf("ReasonOf(wrapped) = %q, want %q", ReasonOf(wrapped), ReasonStorageUnavailable)
	}
	if wrapped.Message != "Registry storage unavailable" {
		t.Fatalf("Message = %q, unexpected value", wrapped.Message)
	}
	if !strings.Contains(wrapped.Error(), cause.Error()) {
		t.Fatalf("Error() = %q, expected wrapped cause", wrapped.Error())
	}

	defaulted := Wrap("", "", "msg", cause)
	if CodeOf(defaulted) != CodeInternal {
		t.Fatalf("CodeOf(defaulted) = %q, want %q", CodeOf(defaulted), CodeInternal)
	}
	if ReasonOf(defaulted) != ReasonInternal {
		t.Fatalf("ReasonOf(defaulted) = %q, want %q", ReasonOf(defaulted), ReasonInternal)
	}
}

func TestNilAndPlainErrors(t *testing.T) {
	if CodeOf(nil) != "" {
		t.Fatalf("CodeOf(nil) = %q, want empty", CodeOf(nil))
	}
	if ReasonOf(nil) != "" {
		t.Fatalf("ReasonOf(nil) = %q, want empty", ReasonOf(nil))
	}
	if IsCode(nil, CodeInternal) {
		t.Fatal("IsCode(nil, CodeInternal) = true, want false")
	}

	plain := stderrors.New("plain error")
	if CodeOf(plain) != CodeInternal {
		t.Fatalf("CodeOf(plain) = %q, want %q", CodeOf(plain), CodeInternal)
	}
	if ReasonOf(plain) != ReasonInternal {
		t.Fatalf("ReasonOf(plain) = %q, want %q", ReasonOf(plain), ReasonInternal)
	}
	if !IsCode(plain, CodeInternal) {
		t.Fatal("IsCode(plain, CodeInternal) = false, want true")
	}

	var nilErr *Error
	if nilErr.Error() != "" {
		t.Fatalf("(*Error)(nil).Error() = %q, want empty", nilErr.Error())
	}
	if nilErr.Unwrap() != nil {
		t.Fatal("(*Error)(nil).Unwrap() != nil")
	}
}
