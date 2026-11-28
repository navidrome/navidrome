package b

import "errors"

func notSQL(scheme string) error {
	return errors.New("schema '" + scheme + "' not registered")
}
