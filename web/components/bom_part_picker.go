package components

import "encoding/json"

// bomJSString quotes s as a JavaScript string literal for an Alpine x-data expression.
func bomJSString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
