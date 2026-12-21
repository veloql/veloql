package core

// AttemptPhase is where a tab's latest request attempt is.
type AttemptPhase string

const (
	AttemptRunning    AttemptPhase = "running"
	AttemptInstalling AttemptPhase = "installing"
	AttemptSucceeded  AttemptPhase = "succeeded"
	AttemptFailed     AttemptPhase = "failed"
	AttemptCancelled  AttemptPhase = "cancelled"
)

// InterruptedMessage is a restored attempt's error when the session ended
// while it was in flight.
const InterruptedMessage = "Request interrupted"

// RestoredAttempt is the phase and error a saved attempt resumes with: one
// that was still in flight when the session ended failed, interrupted.
func RestoredAttempt(saved, err string) (AttemptPhase, string) {
	switch saved {
	case "pending", string(AttemptRunning), string(AttemptInstalling):
		return AttemptFailed, InterruptedMessage
	}
	return AttemptPhase(saved), err
}
