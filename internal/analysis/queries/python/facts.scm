(function_definition name: (identifier) @name) @function

(call function: (_) @callee arguments: (argument_list) @args) @call

(decorator) @annotation

(import_statement name: (_) @module) @import
(import_from_statement module_name: (_) @module) @import

(class_definition name: (identifier) @name) @class

(assignment left: (identifier) @name right: (_) @value) @const
