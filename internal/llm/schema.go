package llm

// Schema is the JSON-schema "parameters" object of a tool definition. Only the
// keywords the tools use are modeled.
type Schema struct {
	Type       string              `json:"type"`
	Properties map[string]Property `json:"properties"` // keyed by argument name; never nil, so it encodes as {}
	Required   []string            `json:"required,omitempty"`
}

// Property is one argument's schema.
type Property struct {
	Type             string   `json:"type"`
	Description      string   `json:"description,omitempty"`
	Enum             []string `json:"enum,omitempty"`
	Default          any      `json:"default,omitempty"`
	ExclusiveMinimum *float64 `json:"exclusiveMinimum,omitempty"`
	Maximum          *float64 `json:"maximum,omitempty"`
}

// ObjectSchema returns an object schema over props. A nil props map becomes
// an empty one.
func ObjectSchema(props map[string]Property, required ...string) Schema {
	if props == nil {
		props = map[string]Property{}
	}
	return Schema{Type: "object", Properties: props, Required: required}
}
