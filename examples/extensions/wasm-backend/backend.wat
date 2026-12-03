(module
  (import "coddy" "host_call" (func $host_call (param i32 i32) (result i64)))
  (memory (export "memory") 1)
  (global $next (mut i32) (i32.const 4096))
  (data (i32.const 256) "{\"content\":\"hello from wasm\",\"data\":{\"ok\":true}}")
  (func (export "coddy_alloc") (param $size i32) (result i32)
    (local $ptr i32)
    global.get $next
    local.set $ptr
    global.get $next
    local.get $size
    i32.add
    i32.const 7
    i32.add
    i32.const -8
    i32.and
    global.set $next
    local.get $ptr)
  (func (export "coddy_invoke") (param $ptr i32) (param $size i32) (result i64)
    (i64.or
      (i64.extend_i32_u (i32.const 256))
      (i64.shl
        (i64.extend_i32_u (i32.const 48))
        (i64.const 32)))))
