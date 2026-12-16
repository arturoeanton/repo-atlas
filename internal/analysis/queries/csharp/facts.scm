(method_declaration name: (identifier) @name) @function
(constructor_declaration name: (identifier) @name) @function
(local_function_statement name: (identifier) @name) @function

(invocation_expression function: (_) @callee arguments: (argument_list) @args) @call
(object_creation_expression type: (_) @callee) @new

(attribute name: (_) @name) @annotation

(using_directive (_) @module) @import

(enum_declaration name: (identifier) @name body: (enum_member_declaration_list) @members) @enum

(class_declaration name: (identifier) @name) @class
(interface_declaration name: (identifier) @name) @class
(record_declaration name: (identifier) @name) @class

(variable_declarator name: (identifier) @name) @const
(property_declaration name: (identifier) @name value: (_) @value) @const
