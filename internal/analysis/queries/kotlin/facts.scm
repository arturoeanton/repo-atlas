(function_declaration name: (identifier) @name) @function

(call_expression . (_) @callee) @call

(annotation (user_type) @name) @annotation
(annotation (constructor_invocation (user_type) @name (value_arguments) @args)) @annotation

(import (qualified_identifier) @module) @import

(class_declaration name: (identifier) @name) @class
(object_declaration name: (identifier) @name) @class

(property_declaration (variable_declaration (identifier) @name) (string_literal) @value) @const
