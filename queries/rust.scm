; Function and method definitions. Methods inside `impl` blocks are also
; `function_item` nodes; the enclosing type is resolved in NodeToSymbol.
(function_item
  name: (identifier) @func.name) @function

; Direct calls: foo()
(call_expression
  function: (identifier) @call.name) @call

; Method calls: value.method(), including chained calls
(call_expression
  function: (field_expression
    field: (field_identifier) @call.name)) @call

; Path calls: Type::new(), module::func(), crate::a::b()
(call_expression
  function: (scoped_identifier
    name: (identifier) @call.name)) @call

; Turbofish calls: foo::<T>(), Type::<T>::new()
(call_expression
  function: (generic_function
    function: (identifier) @call.name)) @call

(call_expression
  function: (generic_function
    function: (scoped_identifier
      name: (identifier) @call.name))) @call
