(method_declaration name: (identifier) @name) @function
(constructor_declaration name: (identifier) @name) @function

(method_invocation name: (identifier) @name arguments: (argument_list) @args) @call
(object_creation_expression type: (_) @callee arguments: (argument_list) @args) @new

(annotation name: (_) @name arguments: (annotation_argument_list) @args) @annotation
(marker_annotation name: (_) @name) @annotation

(import_declaration (scoped_identifier) @module) @import

(enum_declaration name: (identifier) @name body: (enum_body) @members) @enum

(class_declaration name: (identifier) @name) @class
(interface_declaration name: (identifier) @name) @class

(variable_declarator name: (identifier) @name value: (_) @value) @const
