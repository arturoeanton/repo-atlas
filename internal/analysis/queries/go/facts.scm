; Funciones y métodos
(function_declaration name: (identifier) @name) @function
(method_declaration receiver: (parameter_list) @receiver name: (field_identifier) @name) @function

; Llamadas
(call_expression function: (_) @callee arguments: (argument_list) @args) @call

; Imports
(import_spec path: (_) @module) @import

; Constantes con tipo (enums en Go) y constantes string
(const_spec name: (identifier) @name type: (type_identifier) @type) @typeconst
(const_spec name: (identifier) @name value: (expression_list (interpreted_string_literal) @value)) @const
(var_spec name: (identifier) @name value: (expression_list (_) @value)) @const
(short_var_declaration left: (expression_list (identifier) @name) right: (expression_list (_) @value)) @const

; Tipos
(type_spec name: (type_identifier) @name) @class
