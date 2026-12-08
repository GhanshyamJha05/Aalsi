package extractor

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/aalsi-app/aalsi/pkg/model"
)

// FallbackRuleExtractor extracts events using deterministic rules when Ollama is offline
// This ensures students can immediately test and see extracted deadlines even before installing Ollama
func FallbackRuleExtractor(messages []model.Message) []model.RawExtractedEvent {
	var events []model.RawExtractedEvent

	// Patterns to identify subject/course
	courseRegex := regexp.MustCompile(`(?i)\b(Operating Systems|OS|Database Systems|DBMS|Mathematics|Maths|Computer Networks|CN|Data Structures|DSA|Algorithms|AI|ML)\b`)

	// Patterns for kinds
	examRegex := regexp.MustCompile(`(?i)\b(exam|quiz|midsem|endsem|test|viva)\b`)
	feeRegex := regexp.MustCompile(`(?i)\b(fee|fees|challan|payment)\b`)
	cancelRegex := regexp.MustCompile(`(?i)\b(cancelled|canceled)\b`)
	postponeRegex := regexp.MustCompile(`(?i)\b(postponed|postpone|shifted|extended|rescheduled)\b`)
	assignRegex := regexp.MustCompile(`(?i)\b(assignment|project|lab|homework|submission|report)\b`)

	// Date pattern matches
	datePattern := regexp.MustCompile(`(?i)\b(\d{1,2}(?:st|nd|rd|th)?\s+(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?))\b|\b(\d{1,2}[/-]\d{1,2}(?:[/-]\d{2,4})?)\b|\b(aaj|kal|parso|today|tomorrow|yesterday|friday|monday|tuesday|wednesday|thursday|saturday|sunday)\b`)
	timePattern := regexp.MustCompile(`(?i)\b(\d{1,2}(?::\d{2})?\s*(?:am|pm|baje))\b`)

	for _, m := range messages {
		text := m.Text
		lower := strings.ToLower(text)

		// Ignore pure questions like "assignment kab due hai?" without announcement/deadline declarations
		if isLikelyQuestion(lower) {
			continue
		}

		// Detect Kind
		var kind model.EventKind
		switch {
		case cancelRegex.MatchString(lower):
			kind = model.KindCancellation
		case postponeRegex.MatchString(lower):
			kind = model.KindPostponement
		case examRegex.MatchString(lower):
			kind = model.KindExam
		case feeRegex.MatchString(lower):
			kind = model.KindFee
		case assignRegex.MatchString(lower):
			kind = model.KindAssignment
		default:
			// If message has action or date, treat as notice
			if datePattern.MatchString(lower) && strings.Contains(lower, "due") {
				kind = model.KindNotice
			} else {
				continue
			}
		}

		// Extract subject
		var subject *string
		if mCourse := courseRegex.FindString(text); mCourse != "" {
			cleanCourse := normalizeCourse(mCourse)
			subject = &cleanCourse
		}

		// Extract verbatim date expression
		rawDate := "today"
		if mDate := datePattern.FindString(text); mDate != "" {
			rawDate = mDate
		} else if kind == model.KindCancellation {
			rawDate = "today"
		} else {
			continue // No date expression found
		}

		// Extract time
		var rawTime *string
		if mTime := timePattern.FindString(text); mTime != "" {
			rawTime = &mTime
		}

		// Title generation
		title := generateFallbackTitle(kind, subject, text)

		var refersTo *string
		if kind == model.KindPostponement || kind == model.KindCancellation {
			refers := title
			refersTo = &refers
		}

		events = append(events, model.RawExtractedEvent{
			Kind:               kind,
			Title:              title,
			SubjectOrCourse:    subject,
			RawDateExpression:  rawDate,
			RawTimeExpression:  rawTime,
			RefersToEarlier:    refersTo,
			SourceMessageIDs:   []string{m.ID},
			Confidence:         0.85,
			ExtractionMode:     "rule",
		})
	}

	return events
}

func normalizeCourse(s string) string {
	lower := strings.ToLower(s)
	switch lower {
	case "os", "operating systems":
		return "Operating Systems"
	case "dbms", "database systems":
		return "DBMS"
	case "maths", "mathematics":
		return "Mathematics"
	case "cn", "computer networks":
		return "Computer Networks"
	case "dsa", "data structures":
		return "Data Structures"
	default:
		return s
	}
}

func isLikelyQuestion(lower string) bool {
	if strings.Contains(lower, "kab due") || strings.Contains(lower, "kab hai") || strings.Contains(lower, "when is") || strings.Contains(lower, "is there") {
		return true
	}
	if strings.Contains(lower, "?") {
		// Keep declarative notices that happen to end with "Any doubts?" / "Questions?"
		hasNoticeCue := strings.Contains(lower, "due ") ||
			strings.Contains(lower, "deadline") ||
			strings.Contains(lower, "last date") ||
			strings.Contains(lower, "scheduled") ||
			strings.Contains(lower, "cancelled") ||
			strings.Contains(lower, "canceled") ||
			strings.Contains(lower, "postponed") ||
			strings.Contains(lower, "extended") ||
			strings.Contains(lower, "shifted")
		return !hasNoticeCue
	}
	return false
}

func capitalizeWord(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

func detectActivityLabel(text string) string {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "lab viva"):
		return "Lab Viva"
	case strings.Contains(lower, "viva"):
		return "Viva"
	case strings.Contains(lower, "quiz"):
		return "Quiz"
	case strings.Contains(lower, "midsem"):
		return "Midsem Exam"
	case strings.Contains(lower, "endsem"):
		return "Endsem Exam"
	case strings.Contains(lower, "exam"):
		return "Exam"
	case strings.Contains(lower, "lab"):
		return "Lab"
	case strings.Contains(lower, "assignment"):
		return "Assignment"
	case strings.Contains(lower, "project"):
		return "Project"
	case strings.Contains(lower, "seminar"):
		return "Seminar"
	case strings.Contains(lower, "class"):
		return "Class"
	default:
		return ""
	}
}

func generateFallbackTitle(kind model.EventKind, subject *string, text string) string {
	sub := ""
	if subject != nil {
		sub = *subject + " "
	}
	lower := strings.ToLower(text)

	// Look for numbered activity (e.g. "Assignment 2", "Lab 1", "Quiz 3")
	assignNumRegex := regexp.MustCompile(`(?i)(assignment|lab|quiz|project)\s*#?(\d+)`)
	if m := assignNumRegex.FindStringSubmatch(text); len(m) > 2 {
		return fmt.Sprintf("%s%s %s", sub, capitalizeWord(m[1]), m[2])
	}

	switch kind {
	case model.KindFee:
		switch {
		case strings.Contains(lower, "hostel"):
			return "Hostel Fee Payment"
		case strings.Contains(lower, "mess"):
			return "Mess Fee Payment"
		case strings.Contains(lower, "library") || strings.Contains(lower, "fine"):
			return "Library Fine / Fee"
		case strings.Contains(lower, "exam"):
			return "Semester Exam Fee"
		default:
			return fmt.Sprintf("%sFee Payment", sub)
		}
	case model.KindCancellation:
		if act := detectActivityLabel(text); act != "" {
			return fmt.Sprintf("%s%s", sub, act)
		}
		if sub != "" {
			return fmt.Sprintf("%sClass", sub)
		}
		return "Class Notice"
	case model.KindPostponement:
		if act := detectActivityLabel(text); act != "" {
			return fmt.Sprintf("%s%s", sub, act)
		}
		return fmt.Sprintf("%sUpdate", sub)
	case model.KindExam:
		if act := detectActivityLabel(text); act != "" {
			return fmt.Sprintf("%s%s", sub, act)
		}
		return fmt.Sprintf("%sExam", sub)
	default:
		if act := detectActivityLabel(text); act != "" {
			return fmt.Sprintf("%s%s", sub, act)
		}
		return fmt.Sprintf("%s%s", sub, capitalizeWord(string(kind)))
	}
}
