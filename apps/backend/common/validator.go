package common

import (
	"net/http"

	"github.com/go-playground/validator/v10"
	"github.com/go-playground/validator/v10/non-standard/validators"
)

func NewValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	if err := v.RegisterValidation("notblank", validators.NotBlank); err != nil {
		panic(err)
	}
	return v
}

type requestValidator struct{ engine *validator.Validate }

func (v requestValidator) Validate(_ *http.Request, data any) error {
	return v.engine.Struct(data)
}
