package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/invopop/jsonschema"
	validator "github.com/santhosh-tekuri/jsonschema/v6"
)

// ToolDefinition binds the advertised schema to the function it validates.
// Use Tool to construct one, then pass it to RegisterTool.
type ToolDefinition struct {
	decl   capability
	invoke func(context.Context, json.RawMessage) (any, error)
	err    error
}

var errArguments = errors.New("invalid tool arguments")

// Tool derives an object schema from I. A json:",omitempty" field is optional;
// jsonschema:"description=..." describes a parameter to the Agent.
func Tool[I, O any](name, description string, fn func(context.Context, I) (O, error)) ToolDefinition {
	if fn == nil || strings.TrimSpace(name) == "" || strings.TrimSpace(description) == "" {
		return ToolDefinition{err: errors.New("tool requires a name, description and function")}
	}
	if name != strings.TrimSpace(name) {
		return ToolDefinition{err: errors.New("tool name must not have leading or trailing whitespace")}
	}
	parameters, schema, err := inputSchema(reflect.TypeFor[I]())
	if err != nil {
		return ToolDefinition{err: fmt.Errorf("tool %q: %w", name, err)}
	}
	return ToolDefinition{
		decl: capability{Name: name, Description: description, Parameters: parameters},
		invoke: func(ctx context.Context, raw json.RawMessage) (any, error) {
			value, err := validator.UnmarshalJSON(bytes.NewReader(raw))
			if err != nil || schema.Validate(value) != nil {
				return nil, errArguments
			}
			// Decode the original bytes, never a float64-based intermediate map.
			var input I
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if dec.Decode(&input) != nil {
				return nil, errArguments
			}
			return fn(ctx, input)
		},
	}
}

func inputSchema(t reflect.Type) (raw json.RawMessage, schema *validator.Schema, err error) {
	if t.Kind() != reflect.Struct {
		return nil, nil, errors.New("tool input must be a struct")
	}
	// The reflector panics for unsupported field types such as channels.
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("unsupported tool input type %s", t)
		}
	}()
	r := jsonschema.Reflector{Anonymous: true, ExpandedStruct: t.Name() != ""}
	doc := r.ReflectFromType(t)
	if doc.Type != "object" {
		return nil, nil, errors.New("tool input schema must be an object")
	}
	raw, err = json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	value, err := validator.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	const resource = "urn:icarus:tool-parameters"
	compiler := validator.NewCompiler()
	compiler.UseLoader(nil) // Same self-contained schema contract as Backend.
	if err := compiler.AddResource(resource, value); err != nil {
		return nil, nil, err
	}
	schema, err = compiler.Compile(resource)
	return raw, schema, err
}

// RegisterTool validates a tool before making it available for both discovery and execution.
func (s *Service) RegisterTool(tool ToolDefinition) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return errFrozen
	}
	if s.cfg.AgentKey == "" {
		return errors.New("tools require AgentKey")
	}
	if tool.err != nil {
		return tool.err
	}
	if tool.invoke == nil {
		return errors.New("empty tool definition")
	}
	name := tool.decl.Name
	if _, exists := s.tools[name]; exists {
		return fmt.Errorf("duplicate tool %q", name)
	}
	s.tools[name] = tool
	s.capabilities = append(s.capabilities, tool.decl)
	return nil
}

type publicError struct{ message string }

func (e *publicError) Error() string { return e.message }

// PublicError marks a business error message as safe to share with the Agent.
func PublicError(message string) error { return &publicError{message} }

type callIDKey struct{}

// CallID returns the original tool call ID or an empty string outside a tool call.
func CallID(ctx context.Context) string {
	id, _ := ctx.Value(callIDKey{}).(string)
	return id
}
