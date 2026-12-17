package slack

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"slacker/internal/model"
)

// Action identifies which /booker subcommand was invoked.
type Action string

const (
	ActionHelp    Action = "help"
	ActionBook    Action = "book"
	ActionList    Action = "list"
	ActionRemove  Action = "remove"
	ActionOutcome Action = "outcome"
	ActionStats   Action = "stats"
)

// ParsedCommand represents a parsed /booker invocation.
type ParsedCommand struct {
	Action Action

	// Book fields
	Interviewers      []model.Interviewer
	CandidateInitials string
	ScheduledAt       time.Time

	// Remove / Outcome fields
	BookingID    string
	OutcomeValue model.OutcomeValue
	OutcomeNotes string

	// List / Stats fields
	Filter      model.ListFilter
	CSV         bool
	AllChannels bool
}

var escapedMentionRe = regexp.MustCompile(`^<@([A-Za-z0-9]+)(?:\|([^>]*))?>$`)

// ParseUserMention parses either a Slack escaped mention (<@U0123|alice> or <@U0123>)
// or a raw @username token.
func ParseUserMention(token string) (model.Interviewer, bool) {
	t := strings.TrimSpace(token)
	if m := escapedMentionRe.FindStringSubmatch(t); m != nil {
		uid := m[1]
		uname := strings.TrimSpace(m[2])
		if uname == "" {
			uname = uid
		}
		return model.Interviewer{UserID: uid, Username: uname}, true
	}
	if strings.HasPrefix(t, "@") && len(t) > 1 {
		uname := strings.TrimPrefix(t, "@")
		return model.Interviewer{UserID: uname, Username: uname}, true
	}
	return model.Interviewer{}, false
}

// ParseCommandText parses the text portion of a /booker slash command.
func ParseCommandText(text string) (ParsedCommand, error) {
	tokens := strings.Fields(strings.TrimSpace(text))
	if len(tokens) == 0 {
		return ParsedCommand{Action: ActionHelp}, nil
	}

	sub := strings.ToLower(tokens[0])
	switch sub {
	case "help", "-h", "--help":
		return ParsedCommand{Action: ActionHelp}, nil
	case "list", "ls":
		return parseListOrStats(ActionList, tokens[1:])
	case "stats":
		return parseListOrStats(ActionStats, tokens[1:])
	case "remove", "rm", "cancel", "delete":
		if len(tokens) != 2 {
			return ParsedCommand{}, errors.New("usage: `/booker remove <id>`")
		}
		return ParsedCommand{
			Action:    ActionRemove,
			BookingID: strings.TrimSpace(tokens[1]),
		}, nil
	case "outcome":
		if len(tokens) < 3 {
			return ParsedCommand{}, errors.New("usage: `/booker outcome <id> <pass|fail|no_show|withdrew|cancelled> [notes]`")
		}
		ov, err := model.ParseOutcome(tokens[2])
		if err != nil {
			return ParsedCommand{}, err
		}
		notes := ""
		if len(tokens) > 3 {
			notes = strings.Join(tokens[3:], " ")
		}
		return ParsedCommand{
			Action:       ActionOutcome,
			BookingID:    strings.TrimSpace(tokens[1]),
			OutcomeValue: ov,
			OutcomeNotes: notes,
		}, nil
	default:
		// If the first token looks like a user mention, treat as booking.
		if _, ok := ParseUserMention(tokens[0]); ok {
			return parseBook(tokens)
		}
		return ParsedCommand{}, fmt.Errorf("unknown subcommand %q — run `/booker help` for usage", tokens[0])
	}
}

func parseBook(tokens []string) (ParsedCommand, error) {
	var interviewers []model.Interviewer
	seen := make(map[string]struct{})
	idx := 0

	for idx < len(tokens) {
		iv, ok := ParseUserMention(tokens[idx])
		if !ok {
			break
		}
		if _, dup := seen[iv.UserID]; !dup {
			interviewers = append(interviewers, iv)
			seen[iv.UserID] = struct{}{}
		}
		idx++
	}

	if len(interviewers) == 0 {
		return ParsedCommand{}, errors.New("usage: `/booker @user1 [@user2 ...] <initials> <datetime>`")
	}
	if idx >= len(tokens) {
		return ParsedCommand{}, errors.New("missing candidate initials and datetime — usage: `/booker @user1 <initials> <datetime>`")
	}

	initials, err := model.NormalizeInitials(tokens[idx])
	if err != nil {
		return ParsedCommand{}, err
	}
	idx++

	if idx >= len(tokens) {
		return ParsedCommand{}, errors.New("missing datetime — e.g. `2026-12-20T14:00` or `2026-12-20 14:00`")
	}

	dtStr := strings.Join(tokens[idx:], " ")
	scheduledAt, err := model.ParseDateTimeUK(dtStr)
	if err != nil {
		return ParsedCommand{}, err
	}

	return ParsedCommand{
		Action:            ActionBook,
		Interviewers:      interviewers,
		CandidateInitials: initials,
		ScheduledAt:       scheduledAt,
	}, nil
}

func parseListOrStats(action Action, args []string) (ParsedCommand, error) {
	cmd := ParsedCommand{Action: action}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--csv":
			cmd.CSV = true
		case "--all":
			cmd.Filter.IncludeCancelled = true
		case "--all-channels":
			cmd.AllChannels = true
		case "--user", "-u":
			if i+1 >= len(args) {
				return ParsedCommand{}, errors.New("--user requires a Slack @mention")
			}
			i++
			iv, ok := ParseUserMention(args[i])
			if !ok {
				cmd.Filter.InterviewerUsername = strings.TrimPrefix(args[i], "@")
			} else if strings.HasPrefix(args[i], "<@") {
				cmd.Filter.InterviewerUserID = iv.UserID
			} else {
				cmd.Filter.InterviewerUsername = iv.Username
			}
		case "--candidate", "-c":
			if i+1 >= len(args) {
				return ParsedCommand{}, errors.New("--candidate requires initials")
			}
			i++
			initials, err := model.NormalizeInitials(args[i])
			if err != nil {
				return ParsedCommand{}, err
			}
			cmd.Filter.CandidateInitials = initials
		case "--from":
			if i+1 >= len(args) {
				return ParsedCommand{}, errors.New("--from requires a YYYY-MM-DD date")
			}
			i++
			t, err := model.ParseDateBoundUK(args[i], false)
			if err != nil {
				return ParsedCommand{}, err
			}
			cmd.Filter.From = &t
		case "--to":
			if i+1 >= len(args) {
				return ParsedCommand{}, errors.New("--to requires a YYYY-MM-DD date")
			}
			i++
			t, err := model.ParseDateBoundUK(args[i], true)
			if err != nil {
				return ParsedCommand{}, err
			}
			cmd.Filter.To = &t
		case "--outcome", "-o":
			if i+1 >= len(args) {
				return ParsedCommand{}, errors.New("--outcome requires a value (pass|fail|no_show|withdrew|cancelled|pending)")
			}
			i++
			val := strings.ToLower(strings.TrimSpace(args[i]))
			if val != "pending" {
				if _, err := model.ParseOutcome(val); err != nil {
					return ParsedCommand{}, err
				}
			}
			cmd.Filter.Outcome = val
		default:
			return ParsedCommand{}, fmt.Errorf("unknown flag %q — run `/booker help` for usage", arg)
		}
	}

	return cmd, nil
}

// HelpText returns the Slack usage message for /booker.
func HelpText() string {
	return strings.TrimSpace(
		"*`/booker` — Interview Booking & Tracking*\n\n" +
			"*Commands:*\n" +
			"• `/booker @alice @bob JD 2026-12-20T14:00` — Book an interview (naive times use UK Europe/London, stored in UTC; posts in channel)\n" +
			"• `/booker list [--user @alice] [--candidate JD] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--outcome pass|fail|no_show|withdrew|cancelled|pending] [--all] [--all-channels] [--csv]` — List interviews privately (with `--csv` sent to your DM)\n" +
			"• `/booker remove <id>` — Cancel a booking by ID (posts in channel)\n" +
			"• `/booker outcome <id> <pass|fail|no_show|withdrew|cancelled> [notes]` — Record an interview outcome (posts in channel)\n" +
			"• `/booker stats [--user @alice] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--all-channels] [--csv]` — Show interviewer pass/fail trends privately\n" +
			"• `/booker help` — Show this help message",
	)
}
