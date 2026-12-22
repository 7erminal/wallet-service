package domain

import (
	"fmt"
	"sort"
)

const (
	ModePercentage    = "percentage"
	ModeFixedPriority = "fixed_priority"
)

// Skip reasons recorded on a deposit so history can explain a split.
const (
	SkipPocketUnavailable = "pocket_unavailable" // archived or missing
	SkipNoGoal            = "no_goal"
	SkipGoalReached       = "goal_reached"
	SkipInvalidItem       = "invalid_item"
)

// PocketState is what the allocator needs to know about an active pocket.
type PocketState struct {
	ID      string
	Balance int64
	Goal    *int64
}

// RuleItem is one pocket's share of a rule.
//
//	percentage mode:     PercentBp (basis points of the deposit)
//	fixed_priority mode: FixedAmountMinor (a fixed amount per deposit) OR
//	                     FillToGoal (top the pocket up to its goal),
//	                     processed in ascending Priority.
type RuleItem struct {
	PocketID         string
	Priority         int
	PercentBp        *int
	FixedAmountMinor *int64
	FillToGoal       bool
}

type Rule struct {
	Mode  string
	Items []RuleItem
}

type Allocation struct {
	PocketID    string
	AmountMinor int64
}

type Skipped struct {
	PocketID string
	Reason   string
}

// Split is the result of allocating one deposit. Always:
//
//	MainMinor + sum(Allocations) == deposit amount, and every part >= 0.
type Split struct {
	Allocations []Allocation
	MainMinor   int64
	Skipped     []Skipped
}

func sortedItems(items []RuleItem) []RuleItem {
	out := append([]RuleItem(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].PocketID < out[j].PocketID
	})
	return out
}

// Allocate splits a deposit between pockets and the main balance. It is pure
// and deterministic. pockets must contain only ACTIVE pockets; an item whose
// pocket is absent is skipped (recorded, never an error), so a pocket archived
// after the rule was saved cannot break deposits.
//
// Rounding: percentage shares are floored, and whatever rounding leaves over
// stays in main, so money is never created or lost.
func Allocate(amount int64, rule *Rule, pockets map[string]PocketState) (Split, error) {
	if err := ValidateAmount(amount); err != nil {
		return Split{}, err
	}
	split := Split{MainMinor: amount}
	if rule == nil || len(rule.Items) == 0 {
		return split, nil
	}

	remaining := amount
	items := sortedItems(rule.Items)

	switch rule.Mode {
	case ModePercentage:
		total := 0
		for _, it := range items {
			if it.PercentBp != nil {
				total += *it.PercentBp
			}
		}
		if total > TotalBasisPoints {
			return Split{}, ErrRuleInvalid.With("percentages add up to more than 100%")
		}
		for _, it := range items {
			if _, ok := pockets[it.PocketID]; !ok {
				split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipPocketUnavailable})
				continue
			}
			if it.PercentBp == nil || *it.PercentBp <= 0 {
				split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipInvalidItem})
				continue
			}
			share := amount * int64(*it.PercentBp) / TotalBasisPoints // floor; cannot overflow (see MaxAmountMinor)
			if share > 0 {
				split.Allocations = append(split.Allocations, Allocation{it.PocketID, share})
				remaining -= share
			}
		}

	case ModeFixedPriority:
		for _, it := range items {
			if remaining == 0 {
				break
			}
			ps, ok := pockets[it.PocketID]
			if !ok {
				split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipPocketUnavailable})
				continue
			}
			var want int64
			switch {
			case it.FillToGoal:
				if ps.Goal == nil {
					split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipNoGoal})
					continue
				}
				want = *ps.Goal - ps.Balance
				if want <= 0 {
					split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipGoalReached})
					continue
				}
			case it.FixedAmountMinor != nil && *it.FixedAmountMinor > 0:
				want = *it.FixedAmountMinor
			default:
				split.Skipped = append(split.Skipped, Skipped{it.PocketID, SkipInvalidItem})
				continue
			}
			take := want
			if take > remaining {
				take = remaining
			}
			split.Allocations = append(split.Allocations, Allocation{it.PocketID, take})
			remaining -= take
		}

	default:
		return Split{}, ErrRuleInvalid.With(fmt.Sprintf("unknown allocation mode %q", rule.Mode))
	}

	split.MainMinor = remaining
	return split, nil
}

// MaxRuleItems caps a rule's size.
const MaxRuleItems = 50

// ValidateRule checks a rule a user wants to save. pockets must hold the
// wallet's ACTIVE pockets.
func ValidateRule(rule Rule, pockets map[string]PocketState) *Error {
	if rule.Mode != ModePercentage && rule.Mode != ModeFixedPriority {
		return ErrRuleInvalid.With("mode must be 'percentage' or 'fixed_priority'")
	}
	if len(rule.Items) > MaxRuleItems {
		return ErrRuleInvalid.With("too many items in the rule")
	}

	seenPocket := map[string]bool{}
	seenPriority := map[int]bool{}
	totalBp := 0

	for _, it := range rule.Items {
		ps, ok := pockets[it.PocketID]
		if !ok {
			return ErrRuleInvalid.With("every item must reference an active pocket of this wallet")
		}
		if seenPocket[it.PocketID] {
			return ErrRuleInvalid.With("a pocket can appear only once in a rule")
		}
		seenPocket[it.PocketID] = true

		switch rule.Mode {
		case ModePercentage:
			if it.PercentBp == nil || *it.PercentBp < 1 || *it.PercentBp > TotalBasisPoints {
				return ErrRuleInvalid.With("PercentBp must be between 1 and 10000 (10000 = 100%)")
			}
			if it.FixedAmountMinor != nil || it.FillToGoal {
				return ErrRuleInvalid.With("percentage rules cannot use fixed amounts or fill-to-goal")
			}
			totalBp += *it.PercentBp

		case ModeFixedPriority:
			if it.PercentBp != nil {
				return ErrRuleInvalid.With("fixed_priority rules cannot use PercentBp")
			}
			hasFixed := it.FixedAmountMinor != nil
			if hasFixed == it.FillToGoal { // both or neither
				return ErrRuleInvalid.With("each item needs exactly one of FixedAmountMinor or FillToGoal")
			}
			if hasFixed && (*it.FixedAmountMinor <= 0 || *it.FixedAmountMinor > MaxAmountMinor) {
				return ErrRuleInvalid.With("FixedAmountMinor must be a positive amount within the allowed maximum")
			}
			if it.FillToGoal && ps.Goal == nil {
				return ErrGoalRequired
			}
			if it.Priority < 0 {
				return ErrRuleInvalid.With("Priority cannot be negative")
			}
			if seenPriority[it.Priority] {
				return ErrRuleInvalid.With("each item needs a distinct Priority")
			}
			seenPriority[it.Priority] = true
		}
	}
	if rule.Mode == ModePercentage && totalBp > TotalBasisPoints {
		return ErrRuleInvalid.With("percentages add up to more than 100%")
	}
	return nil
}
