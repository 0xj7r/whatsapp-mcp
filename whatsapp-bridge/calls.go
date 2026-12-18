package main

import (
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// CallRecord is a persisted WhatsApp call lifecycle row.
type CallRecord struct {
	CallID     string
	CallerJID  string
	CallerName string
	ChatJID    string
	IsGroup    bool
	MediaType  string
	Status     string
	StartedAt  time.Time
	EndedAt    *time.Time
}

const (
	callStatusInProgress = "in_progress"
	callStatusAnswered   = "answered"
	callStatusRejected   = "rejected"
	callStatusMissed     = "missed"
	callStatusEnded      = "ended"
)

// StoreCallOffer inserts a new call row. INSERT OR IGNORE so duplicate offers
// do not clobber a call already further along in its lifecycle.
func (store *MessageStore) StoreCallOffer(callID, callerJID, callerName, chatJID, mediaType string, isGroup bool, startedAt time.Time) error {
	_, err := store.db.Exec(
		`INSERT OR IGNORE INTO calls
		 (call_id, caller_jid, caller_name, chat_jid, is_group, media_type, status, started_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		callID, callerJID, callerName, chatJID, isGroup, mediaType, callStatusInProgress, startedAt.UTC(),
	)
	return err
}

// MarkCallAnswered moves in_progress → answered.
func (store *MessageStore) MarkCallAnswered(callID string) error {
	_, err := store.db.Exec(
		`UPDATE calls SET status = ?
		 WHERE call_id = ? AND status = ?`,
		callStatusAnswered, callID, callStatusInProgress,
	)
	return err
}

// MarkCallRejected moves in_progress → rejected.
func (store *MessageStore) MarkCallRejected(callID string) error {
	_, err := store.db.Exec(
		`UPDATE calls SET status = ?
		 WHERE call_id = ? AND status = ?`,
		callStatusRejected, callID, callStatusInProgress,
	)
	return err
}

// MarkCallTerminated sets ended_at and finalizes status:
// in_progress → missed, answered → ended, otherwise preserve (e.g. rejected).
func (store *MessageStore) MarkCallTerminated(callID string, endedAt time.Time) error {
	_, err := store.db.Exec(
		`UPDATE calls SET
			ended_at = ?,
			status = CASE status
				WHEN ? THEN ?
				WHEN ? THEN ?
				ELSE status
			END
		 WHERE call_id = ?`,
		endedAt.UTC(),
		callStatusInProgress, callStatusMissed,
		callStatusAnswered, callStatusEnded,
		callID,
	)
	return err
}

// GetCall returns a call by ID, or sql.ErrNoRows when missing.
func (store *MessageStore) GetCall(callID string) (*CallRecord, error) {
	row := store.db.QueryRow(
		`SELECT call_id, caller_jid, COALESCE(caller_name, ''), chat_jid, is_group,
		        COALESCE(media_type, ''), status, started_at, ended_at
		 FROM calls WHERE call_id = ?`,
		callID,
	)
	var rec CallRecord
	var endedAt *time.Time
	err := row.Scan(
		&rec.CallID, &rec.CallerJID, &rec.CallerName, &rec.ChatJID, &rec.IsGroup,
		&rec.MediaType, &rec.Status, &rec.StartedAt, &endedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.EndedAt = endedAt
	return &rec, nil
}

// ResolveCallerName looks up a display name from the chats table when known.
func (store *MessageStore) ResolveCallerName(callerJID string) string {
	if callerJID == "" {
		return ""
	}
	var name string
	err := store.db.QueryRow(`SELECT name FROM chats WHERE jid = ?`, callerJID).Scan(&name)
	if err != nil || name == "" {
		// Try bare user match (sender often stored without server suffix in messages).
		_ = store.db.QueryRow(
			`SELECT name FROM chats WHERE jid LIKE ? LIMIT 1`,
			callerJID+"%",
		).Scan(&name)
	}
	return name
}

// callChatJID resolves the stable chat key for a call. Prefer GroupJID, then
// CallCreator (stable across Accept), then From. Using From alone breaks Accept
// updates when the accepting device JID differs from the offer From.
func callChatJID(meta types.BasicCallMeta) string {
	if !meta.GroupJID.IsEmpty() {
		return meta.GroupJID.String()
	}
	if !meta.CallCreator.IsEmpty() {
		return meta.CallCreator.ToNonAD().String()
	}
	return meta.From.ToNonAD().String()
}

func callCallerJID(meta types.BasicCallMeta) string {
	if !meta.CallCreator.IsEmpty() {
		return meta.CallCreator.ToNonAD().String()
	}
	if !meta.From.IsEmpty() {
		return meta.From.ToNonAD().String()
	}
	return ""
}

func handleCallOffer(messageStore *MessageStore, meta types.BasicCallMeta, mediaType string, isGroup bool, logger waLog.Logger) {
	chatJID := callChatJID(meta)
	callerJID := callCallerJID(meta)
	callerName := messageStore.ResolveCallerName(callerJID)
	startedAt := meta.Timestamp
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}

	if err := messageStore.StoreCallOffer(meta.CallID, callerJID, callerName, chatJID, mediaType, isGroup, startedAt); err != nil {
		logger.Warnf("Failed to store call offer: %v", err)
		return
	}

	logger.Infof("Call offer: id=%s media=%s from=%s chat=%s group=%v",
		meta.CallID, mediaType, callerJID, chatJID, isGroup)

	// Immediate push so downstream alerting can page on ring, not after hangup.
	DispatchWebhook(WebhookEvent{
		Type:       "call.offer",
		OccurredAt: formatWebhookTime(startedAt),
		CallID:     meta.CallID,
		CallerJID:  callerJID,
		CallerName: callerName,
		ChatJID:    chatJID,
		IsGroup:    boolPtr(isGroup),
		MediaType:  mediaType,
		Status:     callStatusInProgress,
	})
}

func handleCallAccept(messageStore *MessageStore, meta types.BasicCallMeta, logger waLog.Logger) {
	if err := messageStore.MarkCallAnswered(meta.CallID); err != nil {
		logger.Warnf("Failed to mark call answered: %v", err)
		return
	}
	pushCallStateWebhook(messageStore, "call.accept", meta, "", time.Now().UTC(), logger)
}

func handleCallReject(messageStore *MessageStore, meta types.BasicCallMeta, logger waLog.Logger) {
	if err := messageStore.MarkCallRejected(meta.CallID); err != nil {
		logger.Warnf("Failed to mark call rejected: %v", err)
		return
	}
	pushCallStateWebhook(messageStore, "call.reject", meta, "", time.Now().UTC(), logger)
}

func handleCallTerminate(messageStore *MessageStore, evt *events.CallTerminate, logger waLog.Logger) {
	endedAt := evt.Timestamp
	if endedAt.IsZero() {
		endedAt = time.Now().UTC()
	}
	if err := messageStore.MarkCallTerminated(evt.CallID, endedAt); err != nil {
		logger.Warnf("Failed to mark call terminated: %v", err)
		return
	}
	pushCallStateWebhook(messageStore, "call.terminate", evt.BasicCallMeta, evt.Reason, endedAt, logger)
}

func pushCallStateWebhook(messageStore *MessageStore, eventType string, meta types.BasicCallMeta, reason string, occurredAt time.Time, logger waLog.Logger) {
	rec, err := messageStore.GetCall(meta.CallID)
	if err != nil {
		// Fall back to meta if the row is missing (should be rare).
		logger.Warnf("Call webhook without stored row id=%s: %v", meta.CallID, err)
		isGroup := !meta.GroupJID.IsEmpty()
		DispatchWebhook(WebhookEvent{
			Type:       eventType,
			OccurredAt: formatWebhookTime(occurredAt),
			CallID:     meta.CallID,
			CallerJID:  callCallerJID(meta),
			ChatJID:    callChatJID(meta),
			IsGroup:    boolPtr(isGroup),
			Reason:     reason,
		})
		return
	}

	DispatchWebhook(WebhookEvent{
		Type:       eventType,
		OccurredAt: formatWebhookTime(occurredAt),
		CallID:     rec.CallID,
		CallerJID:  rec.CallerJID,
		CallerName: rec.CallerName,
		ChatJID:    rec.ChatJID,
		IsGroup:    boolPtr(rec.IsGroup),
		MediaType:  rec.MediaType,
		Status:     rec.Status,
		Reason:     reason,
	})
}

func normalizeCallMediaType(media string) string {
	switch media {
	case "video":
		return "video"
	case "audio", "voice", "":
		return "audio"
	default:
		return media
	}
}

func describeCallOfferNotice(v *events.CallOfferNotice) (mediaType string, isGroup bool) {
	mediaType = normalizeCallMediaType(v.Media)
	isGroup = v.Type == "group" || !v.BasicCallMeta.GroupJID.IsEmpty()
	return mediaType, isGroup
}
