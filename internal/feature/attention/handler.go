package attention

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/notify"
)

// Handler serves what this server has to say needs the operator. Every server
// answers for itself; Home asks each with ?node=.
type Handler struct{ Evaluator *Evaluator }

// GetAttention handles GET /system/attention.
func (h *Handler) GetAttention(c echo.Context) error {
	return response.OK(c, h.Evaluator.Report(c.Request().Context()))
}

// DismissItem handles POST /system/attention/dismiss {id, always}.
func (h *Handler) DismissItem(c echo.Context) error {
	var req struct {
		ID     string `json:"id"`
		Always bool   `json:"always"`
	}
	if err := c.Bind(&req); err != nil || req.ID == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "Name the item by its id")
	}
	return answer(c)(h.Evaluator.Dismiss(c.Request().Context(), req.ID, req.Always))
}

// RestoreItem handles POST /system/attention/restore: {id} for what was put
// aside, {kind, subject} for what was hidden for good.
func (h *Handler) RestoreItem(c echo.Context) error {
	var req struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
	}
	if err := c.Bind(&req); err != nil || req.ID == "" && req.Kind == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "Name the item by its id, or by its kind and subject")
	}
	if req.ID != "" {
		return answer(c)(h.Evaluator.Restore(c.Request().Context(), req.ID))
	}
	return answer(c)(h.Evaluator.RestoreMuted(c.Request().Context(), req.Kind, req.Subject))
}

func answer(c echo.Context) func(notify.Report, error) error {
	return func(r notify.Report, err error) error {
		switch {
		case errors.Is(err, ErrItemGone):
			return response.Fail(c, http.StatusConflict, response.ErrAttentionItemGone, "The item is over or has changed")
		case err != nil:
			return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "Could not keep that: "+response.SanitizeOutput(err.Error()))
		}
		return response.OK(c, r)
	}
}
