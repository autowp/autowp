package autowp

import (
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
)

func TestFeedbackLimits(t *testing.T) {
	t.Parallel()

	feedback := &pb.Feedback{
		Name:    strings.Repeat("я", 255),
		Email:   strings.Repeat("a", 64) + "@" + strings.Repeat("b.", 93) + "org",
		Message: strings.Repeat("汽", 65536),
	}
	violations, err := validateFeedback(feedback, false, "")
	require.NoError(t, err)
	require.Empty(t, violations)

	feedback.Name += "!"
	feedback.Email = "b" + feedback.GetEmail()
	feedback.Message += "!"
	violations, err = validateFeedback(feedback, false, "")
	require.NoError(t, err)
	require.Len(t, violations, 3)
	require.Equal(t, "name", violations[0].GetField())
	require.Equal(t, "email", violations[1].GetField())
	require.Equal(t, "message", violations[2].GetField())
}
