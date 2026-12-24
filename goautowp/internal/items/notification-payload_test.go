package items

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNotificationPayload(t *testing.T) {
	t.Parallel()

	event := Notification{
		EngineNames: map[int64]map[string]string{456: {"ru": "Двигатель", "en": "Engine"}},
		Item: &Item{
			ID:       123,
			Today:    sql.NullBool{Valid: true},
			Produced: sql.NullInt32{Valid: true},
			EngineItemID: sql.NullInt64{
				Int64: 456,
				Valid: true,
			},
			BeginModelYearFraction: sql.NullString{Valid: true},
			NameOnly:               "Model",
			SpecShortName:          "Spec",
		},
		Previous: &Item{ID: 123},
		Changes:  []string{"name"},
	}
	data, err := json.Marshal(event.payload())
	require.NoError(t, err)

	var decoded notificationPayload

	require.NoError(t, json.Unmarshal(data, &decoded))
	require.Equal(t, event, decoded.event())
}
