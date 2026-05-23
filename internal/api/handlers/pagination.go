package handlers

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
)

// PageRequest holds cursor-based pagination parameters.
type PageRequest struct {
	Cursor string `query:"cursor"`
	Limit  int    `query:"limit"`
}

// ParsePage extracts pagination from query params with defaults.
func ParsePage(c fiber.Ctx) PageRequest {
	limit := 20
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	p := PageRequest{
		Cursor: c.Query("cursor"),
		Limit:  limit,
	}
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	return p
}

// PageResponse wraps paginated results.
type PageResponse struct {
	Items      any    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// Paginate applies cursor-based pagination to a slice.
func Paginate[T any](items []T, cursor string, limit int, getID func(T) string) PageResponse {
	start := 0
	if cursor != "" {
		for i, item := range items {
			if getID(item) == cursor {
				start = i + 1
				break
			}
		}
	}

	end := start + limit
	if end > len(items) {
		end = len(items)
	}

	page := items[start:end]
	hasMore := end < len(items)
	nextCursor := ""
	if hasMore && len(page) > 0 {
		nextCursor = getID(page[len(page)-1])
	}

	return PageResponse{
		Items:      page,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}
}
