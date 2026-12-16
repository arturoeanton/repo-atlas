(function_declaration name: (identifier) @name) @function
(method_definition name: (_) @name) @function
(variable_declarator name: (identifier) @name value: [(arrow_function) (function_expression)]) @function

(call_expression function: (_) @callee arguments: (arguments) @args) @call
(new_expression constructor: (_) @callee) @new

(decorator) @annotation

(import_statement source: (string) @module) @import

(enum_declaration name: (identifier) @name body: (enum_body) @members) @enum

(class_declaration name: (_) @name) @class
(interface_declaration name: (_) @name) @class

(variable_declarator name: (identifier) @name value: (_) @value) @const

; Config objects: { API_PREFIX: "/v1" } (only UPPER_CASE keys are kept)
(pair key: (property_identifier) @name value: (string) @value) @const

; CommonJS exports: exports.getOrder = async (req, res) => {...}
(assignment_expression left: (member_expression property: (property_identifier) @name) right: [(arrow_function) (function_expression)]) @function
