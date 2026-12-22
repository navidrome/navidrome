package log

// Copied from https://github.com/whuang8/redactrus (MIT License)
// Copyright (c) 2018 William Huang

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/sirupsen/logrus"
)

// Hook is a logrus hook for redacting information from logs
type Hook struct {
	// Messages with a log level not contained in this array
	// will not be dispatched. If empty, all messages will be dispatched.
	AcceptedLevels []logrus.Level
	RedactionList  []string
	redactionKeys  []*regexp.Regexp
}

// Levels returns the user defined AcceptedLevels
// If AcceptedLevels is empty, all logrus levels are returned
func (h *Hook) Levels() []logrus.Level {
	if len(h.AcceptedLevels) == 0 {
		return logrus.AllLevels
	}
	return h.AcceptedLevels
}

// Fire redacts values in a log Entry that match
// with keys defined in the RedactionList
func (h *Hook) Fire(e *logrus.Entry) error {
	if err := h.initRedaction(); err != nil {
		return err
	}
	redactSecrets(e)
	for _, re := range h.redactionKeys {
		// Redact based on key matching in Data fields
		for k, v := range e.Data {
			if re.MatchString(k) {
				e.Data[k] = "[REDACTED]"
				continue
			}
			if v == nil {
				continue
			}
			switch reflect.TypeOf(v).Kind() {
			case reflect.String:
				// Via reflect: named string types (e.g. enums) have Kind String but fail v.(string).
				// They also never equal a string, so they are always stored as plain strings.
				if hidden := replaceMatches(re, reflect.ValueOf(v).String()); hidden != v {
					e.Data[k] = hidden
				}
				continue
			case reflect.Map:
				s := fmt.Sprintf("%+v", v)
				e.Data[k] = replaceMatches(re, s)
				continue
			}
		}

		// Redact based on text matching in the Message field
		e.Message = replaceMatches(re, e.Message)
	}

	return nil
}

// replaceMatches checks for a match first because ReplaceAllString copies the string even without one.
func replaceMatches(re *regexp.Regexp, s string) string {
	if !re.MatchString(s) {
		return s
	}
	return re.ReplaceAllString(s, "$1[REDACTED]$2")
}

// redactSecrets hides the values marked with WithSecrets in the context the entry was logged with.
func redactSecrets(e *logrus.Entry) {
	secrets := secretsFrom(e.Context)
	if len(secrets) == 0 {
		return
	}
	hide := func(s string) string {
		for _, secret := range secrets {
			s = strings.ReplaceAll(s, secret, "[REDACTED]")
		}
		return s
	}
	e.Message = hide(e.Message)
	for k, v := range e.Data {
		if v == nil {
			continue
		}
		// fmt.Sprint renders like the text formatter and survives typed-nil errors; []byte is written raw.
		var s string
		switch v := v.(type) {
		case string:
			s = v
		case []byte:
			s = string(v)
		default:
			s = fmt.Sprint(v)
		}
		if hidden := hide(s); hidden != s {
			e.Data[k] = hidden
		}
	}
}

func (h *Hook) initRedaction() error {
	if len(h.redactionKeys) == 0 {
		for _, redactionKey := range h.RedactionList {
			re, err := regexp.Compile(redactionKey)
			if err != nil {
				return err
			}
			h.redactionKeys = append(h.redactionKeys, re)
		}
	}
	return nil
}

func (h *Hook) redact(msg string) (string, error) {
	if err := h.initRedaction(); err != nil {
		return msg, err
	}
	for _, re := range h.redactionKeys {
		msg = replaceMatches(re, msg)
	}

	return msg, nil
}
