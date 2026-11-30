// Package inventory implements stock counts: a session walks through bins one at a time,
// the person counts what is really in each one, and validating a bin replaces the recorded
// stock with the counted quantities (every change is audited) before moving to the next bin.
package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/stock"
)

var (
	// ErrNoBins is returned when there is nothing to count in the chosen scope.
	ErrNoBins = errors.New("no bins to count")
	// ErrSessionFinished is returned when acting on a session that is already finished.
	ErrSessionFinished = errors.New("inventory session is finished")
	// ErrNothingPending is returned by Step when every bin of the session has been handled.
	ErrNothingPending = errors.New("no bin left to count")
	// ErrBinNotInSession is returned when a position does not exist in the session.
	ErrBinNotInSession = errors.New("bin is not part of this session")
	// ErrInvalidCount is returned for a negative counted quantity.
	ErrInvalidCount = errors.New("invalid counted quantity")
)

// Service runs stock counts.
type Service interface {
	// Start creates a session over every bin of one rack (containerID) or of all racks (nil).
	Start(ctx context.Context, userID int64, containerID *int64) (int64, error)
	ListSessions(ctx context.Context, limit int) ([]db.ListInventorySessionsRow, error)
	// Step describes the bin to count: the one at pos, or the first pending one when pos is nil.
	Step(ctx context.Context, sessionID int64, pos *int) (Step, error)
	// Validate stores the counted quantities (assignment id -> counted) for the bin at pos,
	// then returns the position of the next bin to count, or nil when the session is complete.
	Validate(ctx context.Context, sessionID int64, pos int, counts map[int64]int64) (*int, error)
	// Skip leaves the bin at pos uncounted and returns the next position (nil when complete).
	Skip(ctx context.Context, sessionID int64, pos int) (*int, error)
	// Finish closes the session even if bins are still pending.
	Finish(ctx context.Context, sessionID int64) error
	Summary(ctx context.Context, sessionID int64) (Summary, error)
}

// Line is one part counted in a bin.
type Line struct {
	AssignmentID int64
	PartID       int64
	PartName     string
	PartNumber   string
	ImagePath    string
	Expected     int64
	// Others are the other drawers that also hold this part (to group references).
	Others []OtherBin
}

// OtherBin is another drawer holding the same part.
type OtherBin struct {
	BinID         int64
	BinName       string
	ContainerID   int64
	ContainerName string
	Quantity      int64
}

// RackBin is a drawer of the rack on screen, positioned on the rack grid.
type RackBin struct {
	ID               int64
	Name             string
	X, Y             int
	ColSpan, RowSpan int
}

// Rack is the drawer layout of the container holding the drawer being counted.
type Rack struct {
	ContainerID  int64
	ControllerID int64 // 0 when the rack has no LED controller
	Bins         []RackBin
}

// Step is what the counting screen shows for one bin.
type Step struct {
	Session  db.InventorySession
	Bin      db.InventorySessionBin
	Lines    []Line
	Rack     Rack
	Position int
	Total    int
	Done     int
	Skipped  int
	PrevPos  *int
	NextPos  *int
}

// Summary is the result of a session.
type Summary struct {
	Session       db.InventorySession
	Bins          []db.InventorySessionBin
	Counts        []db.InventoryCount
	Discrepancies []db.InventoryCount
	BinsDone      int
	BinsSkipped   int
	BinsPending   int
}

type service struct {
	store  db.Store
	logger *slog.Logger
}

// NewService returns the stock count service.
func NewService(store db.Store, logger *slog.Logger) Service {
	return &service{store: store, logger: logger}
}

func (s *service) Start(ctx context.Context, userID int64, containerID *int64) (int64, error) {
	var scope interface{}
	scopeName := ""
	var scopeID sql.NullInt64
	if containerID != nil {
		scope = sql.NullInt64{Int64: *containerID, Valid: true}
		scopeID = sql.NullInt64{Int64: *containerID, Valid: true}
		c, err := s.store.GetContainer(ctx, *containerID)
		if err != nil {
			return 0, fmt.Errorf("container not found: %w", err)
		}
		scopeName = c.Name
	}
	bins, err := s.store.ListInventoryBins(ctx, scope)
	if err != nil {
		return 0, err
	}
	if len(bins) == 0 {
		return 0, ErrNoBins
	}

	var sessionID int64
	err = s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		sessionID, err = q.CreateInventorySession(ctx, db.CreateInventorySessionParams{
			ScopeContainerID: scopeID,
			ScopeName:        scopeName,
			UserID:           sql.NullInt64{Int64: userID, Valid: userID > 0},
		})
		if err != nil {
			return err
		}
		for i, b := range bins {
			if err := q.AddInventorySessionBin(ctx, db.AddInventorySessionBinParams{
				SessionID: sessionID, Position: int64(i + 1), BinID: b.BinID,
				BinName: b.BinName, ContainerName: b.ContainerName,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return sessionID, err
}

func (s *service) ListSessions(ctx context.Context, limit int) ([]db.ListInventorySessionsRow, error) {
	if limit <= 0 {
		limit = 20
	}
	return s.store.ListInventorySessions(ctx, int64(limit))
}

func nextPending(ctx context.Context, q db.Querier, sessionID int64, after int64) *int {
	row, err := q.GetNextPendingInventoryBin(ctx, db.GetNextPendingInventoryBinParams{SessionID: sessionID, Position: after})
	if err != nil {
		row, err = q.GetFirstPendingInventoryBin(ctx, sessionID)
		if err != nil {
			return nil
		}
	}
	p := int(row.Position)
	return &p
}

func (s *service) Step(ctx context.Context, sessionID int64, pos *int) (Step, error) {
	session, err := s.store.GetInventorySession(ctx, sessionID)
	if err != nil {
		return Step{}, err
	}
	if session.FinishedAt.Valid {
		return Step{}, ErrSessionFinished
	}

	var bin db.InventorySessionBin
	if pos == nil {
		bin, err = s.store.GetFirstPendingInventoryBin(ctx, sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return Step{}, ErrNothingPending
		}
	} else {
		bin, err = s.store.GetInventorySessionBinAt(ctx, db.GetInventorySessionBinAtParams{SessionID: sessionID, Position: int64(*pos)})
		if errors.Is(err, sql.ErrNoRows) {
			return Step{}, ErrBinNotInSession
		}
	}
	if err != nil {
		return Step{}, err
	}

	all, err := s.store.GetInventorySessionBins(ctx, sessionID)
	if err != nil {
		return Step{}, err
	}
	st := Step{Session: session, Bin: bin, Position: int(bin.Position), Total: len(all)}
	for _, b := range all {
		switch b.Status {
		case "done":
			st.Done++
		case "skipped":
			st.Skipped++
		}
		if b.Position < bin.Position {
			p := int(b.Position)
			st.PrevPos = &p
		}
	}
	st.NextPos = nextPending(ctx, s.store, sessionID, bin.Position)
	// The bin on screen is itself still pending, so the wrap-around can land on it: that
	// means no other bin is left, i.e. this is the last one.
	if st.NextPos != nil && *st.NextPos == st.Position {
		st.NextPos = nil
	}

	lines, err := s.store.ListBinStockLines(ctx, sql.NullInt64{Int64: bin.BinID, Valid: true})
	if err != nil {
		return Step{}, err
	}
	for _, l := range lines {
		st.Lines = append(st.Lines, Line{
			AssignmentID: l.AssignmentID, PartID: l.PartID, PartName: l.PartName,
			PartNumber: l.PartNumber.String, ImagePath: l.ImagePath.String, Expected: l.Quantity,
		})
	}
	for i := range st.Lines {
		others, err := s.store.ListOtherBinsForPart(ctx, db.ListOtherBinsForPartParams{PartID: st.Lines[i].PartID, BinID: sql.NullInt64{Int64: bin.BinID, Valid: true}})
		if err != nil {
			return Step{}, err
		}
		for _, o := range others {
			st.Lines[i].Others = append(st.Lines[i].Others, OtherBin{
				BinID: o.BinID, BinName: o.BinName, ContainerID: o.ContainerID,
				ContainerName: o.ContainerName, Quantity: o.Quantity,
			})
		}
	}
	st.Rack = s.rackLayout(ctx, bin.BinID)
	return st, nil
}

// finishIfComplete closes the session when no bin is left pending.
func finishIfComplete(ctx context.Context, q db.Querier, sessionID int64) error {
	if _, err := q.GetFirstPendingInventoryBin(ctx, sessionID); errors.Is(err, sql.ErrNoRows) {
		return q.FinishInventorySession(ctx, sessionID)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *service) Validate(ctx context.Context, sessionID int64, pos int, counts map[int64]int64) (*int, error) {
	for id, c := range counts {
		if c < 0 {
			return nil, fmt.Errorf("%w: %d for stock line %d", ErrInvalidCount, c, id)
		}
	}
	var next *int
	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		session, err := q.GetInventorySession(ctx, sessionID)
		if err != nil {
			return err
		}
		if session.FinishedAt.Valid {
			return ErrSessionFinished
		}
		bin, err := q.GetInventorySessionBinAt(ctx, db.GetInventorySessionBinAtParams{SessionID: sessionID, Position: int64(pos)})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBinNotInSession
		} else if err != nil {
			return err
		}
		lines, err := q.ListBinStockLines(ctx, sql.NullInt64{Int64: bin.BinID, Valid: true})
		if err != nil {
			return err
		}
		// Counting a bin again replaces its earlier counts in this session, but keeps the
		// quantity first expected for each part so the summary shows the net difference
		// since the start of the session rather than only the last pass.
		firstExpected := map[int64]int64{}
		earlier, err := q.ListInventoryCounts(ctx, sessionID)
		if err != nil {
			return err
		}
		for _, c := range earlier {
			if c.BinID == bin.BinID && c.PartID.Valid {
				if _, seen := firstExpected[c.PartID.Int64]; !seen {
					firstExpected[c.PartID.Int64] = c.Expected
				}
			}
		}
		if err := q.DeleteInventoryCountsForBin(ctx, db.DeleteInventoryCountsForBinParams{SessionID: sessionID, BinID: bin.BinID}); err != nil {
			return err
		}
		for _, l := range lines {
			counted, given := counts[l.AssignmentID]
			if !given {
				counted = l.Quantity // a line that was not submitted is left as it is
			}
			before, err := stock.SetQuantity(ctx, q, l.AssignmentID, counted)
			if err != nil {
				return err
			}
			expected := before
			if first, seen := firstExpected[l.PartID]; seen {
				expected = first
			}
			if err := q.RecordInventoryCount(ctx, db.RecordInventoryCountParams{
				SessionID: sessionID, BinID: bin.BinID,
				PartID: sql.NullInt64{Int64: l.PartID, Valid: true}, PartName: l.PartName,
				Expected: expected, Counted: counted,
			}); err != nil {
				return err
			}
		}
		if err := q.SetInventorySessionBinStatus(ctx, db.SetInventorySessionBinStatusParams{Status: "done", ID: bin.ID}); err != nil {
			return err
		}
		next = nextPending(ctx, q, sessionID, bin.Position)
		return finishIfComplete(ctx, q, sessionID)
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

func (s *service) Skip(ctx context.Context, sessionID int64, pos int) (*int, error) {
	var next *int
	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		session, err := q.GetInventorySession(ctx, sessionID)
		if err != nil {
			return err
		}
		if session.FinishedAt.Valid {
			return ErrSessionFinished
		}
		bin, err := q.GetInventorySessionBinAt(ctx, db.GetInventorySessionBinAtParams{SessionID: sessionID, Position: int64(pos)})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBinNotInSession
		} else if err != nil {
			return err
		}
		if bin.Status == "pending" {
			if err := q.SetInventorySessionBinStatus(ctx, db.SetInventorySessionBinStatusParams{Status: "skipped", ID: bin.ID}); err != nil {
				return err
			}
		}
		next = nextPending(ctx, q, sessionID, bin.Position)
		return finishIfComplete(ctx, q, sessionID)
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

func (s *service) Finish(ctx context.Context, sessionID int64) error {
	if _, err := s.store.GetInventorySession(ctx, sessionID); err != nil {
		return err
	}
	return s.store.FinishInventorySession(ctx, sessionID)
}

func (s *service) Summary(ctx context.Context, sessionID int64) (Summary, error) {
	session, err := s.store.GetInventorySession(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	bins, err := s.store.GetInventorySessionBins(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	counts, err := s.store.ListInventoryCounts(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{Session: session, Bins: bins, Counts: counts}
	for _, b := range bins {
		switch b.Status {
		case "done":
			sum.BinsDone++
		case "skipped":
			sum.BinsSkipped++
		default:
			sum.BinsPending++
		}
	}
	for _, c := range counts {
		if c.Counted != c.Expected {
			sum.Discrepancies = append(sum.Discrepancies, c)
		}
	}
	return sum, nil
}

// rackLayout loads the drawer layout of the container holding binID. Failures only
// cost the map (the count itself still works), so they yield an empty Rack.
func (s *service) rackLayout(ctx context.Context, binID int64) Rack {
	b, err := s.store.GetBin(ctx, binID)
	if err != nil {
		return Rack{}
	}
	rack := Rack{ContainerID: b.ContainerID}
	if c, err := s.store.GetContainer(ctx, b.ContainerID); err == nil && c.ControllerID.Valid {
		rack.ControllerID = c.ControllerID.Int64
	}
	bins, err := s.store.GetBinsByContainer(ctx, b.ContainerID)
	if err != nil {
		return rack
	}
	for i, o := range bins {
		rb := RackBin{ID: o.ID, Name: o.Name, X: i, Y: 0, ColSpan: int(max(o.ColSpan, 1)), RowSpan: int(max(o.RowSpan, 1))}
		if o.GridX.Valid && o.GridY.Valid {
			rb.X, rb.Y = int(o.GridX.Int64), int(o.GridY.Int64)
		}
		rack.Bins = append(rack.Bins, rb)
	}
	return rack
}
