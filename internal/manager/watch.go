package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

func init() {
	commandHelp = append(commandHelp, describe("watch", "watch", "Follow manager state until interrupted. Start with an authoritative snapshot and replace it after gaps or reconnects. Connection failures retry with bounded backoff.", "JSON Lines: each record contains either snapshot or event. Replace local state on snapshot. Interrupt exits 0.", "watch"))
}

type streamConsumer struct {
	snapshot func(Snapshot) (bool, error)
	event    func(Event) (bool, error)
}

func watchCLI(ctx context.Context, jsonOutput bool) int {
	encoder := json.NewEncoder(os.Stdout)
	consumer := streamConsumer{
		snapshot: func(s Snapshot) (bool, error) {
			if jsonOutput {
				return false, encoder.Encode(map[string]Snapshot{"snapshot": s})
			}
			_, err := fmt.Printf("SNAPSHOT %d\tdevices=%d\tconfigurations=%d\thealthy=%t\n", s.StateRevision, len(s.Devices), len(s.Configurations), s.Health.Healthy)
			return false, err
		},
		event: func(e Event) (bool, error) {
			if jsonOutput {
				return false, encoder.Encode(map[string]Event{"event": e})
			}
			_, err := fmt.Printf("%d\t%s\t%s\t%s\n", e.EventID, e.Type, e.Resource.ID, e.ReasonCode)
			return false, err
		},
	}
	if failure := followState(ctx, consumer); failure != nil {
		clientFailed(jsonOutput, failure, nil)
		return 1
	}
	return 0
}

// Each reconnect begins a fresh snapshot epoch. Replaying after its cursor
// covers transitions between the read and subscription on the same server.
func followState(ctx context.Context, consumer streamConsumer) *apiError {
	delay := 100 * time.Millisecond
	for ctx.Err() == nil {
		done, failure := streamEpoch(ctx, consumer)
		if ctx.Err() != nil {
			return nil
		}
		if failure != nil && !failure.Retryable {
			return failure
		}
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(3*time.Second, delay*2)
	}
	return nil
}
func streamEpoch(ctx context.Context, consumer streamConsumer) (bool, *apiError) {
	session, failure, err := openManagerSessionContext(ctx)
	if err != nil {
		return false, nil
	}
	if failure != nil {
		return false, failure
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	data, failure, err := session.call("snapshot.get", struct{}{}, "")
	if failure != nil || err != nil {
		return false, failure
	}
	var snapshot Snapshot
	if json.Unmarshal(data, &snapshot) != nil || snapshot.EventCursor.ServerID == "" {
		return false, &apiError{Code: "invalid_response", Message: "missing snapshot cursor"}
	}
	done, err := consumer.snapshot(snapshot)
	if err != nil {
		return false, &apiError{Code: "output_failed", Message: err.Error()}
	}
	if done {
		return true, nil
	}
	cursor := snapshot.EventCursor
	_, failure, err = session.call("events.subscribe", eventsSubscribeParams{AfterEventID: &cursor.EventID, AfterServerID: cursor.ServerID}, "")
	if failure != nil || err != nil {
		return false, failure
	}
	for {
		event, err := readAPIClientEvent(session.reader)
		if err != nil || event.Type == EventManagerResyncRequired || event.EventID != cursor.EventID+1 {
			return false, nil
		}
		cursor.EventID = event.EventID
		done, err := consumer.event(event)
		if err != nil {
			return false, &apiError{Code: "output_failed", Message: err.Error()}
		}
		if done {
			return true, nil
		}
	}
}
