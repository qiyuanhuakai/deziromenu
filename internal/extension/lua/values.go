package lua

import (
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	lua "github.com/yuchanns/moelua"
	"unicode/utf8"
)

func toLua(s *lua.State, x any, depth int) (lua.Value, error) {
	if depth > 10 {
		return lua.Nil(), command.ErrLimit
	}
	switch x := x.(type) {
	case nil:
		return lua.Nil(), nil
	case bool:
		return lua.Bool(x), nil
	case int:
		return lua.Int(int64(x)), nil
	case float64:
		return lua.Float(x), nil
	case string:
		return s.TryString(x)
	case []any:
		t, e := s.TryNewTable(len(x), 0)
		if e != nil {
			return lua.Nil(), e
		}
		pin := s.Pin(t.Value())
		defer pin.Release()
		for i, v := range x {
			z, e := toLua(s, v, depth+1)
			if e != nil {
				return lua.Nil(), e
			}
			if e = t.SetInt(int64(i+1), z); e != nil {
				return lua.Nil(), e
			}
		}
		return t.Value(), nil
	case map[string]any:
		t, e := s.TryNewTable(0, len(x))
		if e != nil {
			return lua.Nil(), e
		}
		pin := s.Pin(t.Value())
		defer pin.Release()
		for k, v := range x {
			z, e := toLua(s, v, depth+1)
			if e != nil {
				return lua.Nil(), e
			}
			if e = t.SetString(k, z); e != nil {
				return lua.Nil(), e
			}
		}
		return t.Value(), nil
	}
	return lua.Nil(), command.ErrInvalid
}

// Visit actual keys. Never allocate based on an untrusted Lua array length.
func fromLua(s *lua.State, v lua.Value, budget *int, depth int) (any, error) {
	*budget -= 4
	if depth > 10 || *budget < 0 {
		return nil, command.ErrLimit
	}
	switch {
	case v.IsNil():
		return nil, nil
	case v.IsString():
		str, _ := s.ToString(v)
		*budget -= len(str)
		if *budget < 0 || !utf8.ValidString(str) {
			return nil, command.ErrLimit
		}
		return str, nil
	case v.IsInt():
		return v.Int(), nil
	case v.IsFloat():
		return v.Float(), nil
	case v.IsBool():
		return v.IsTrue(), nil
	case v.IsTable():
		t := s.TableOf(v)
		obj := map[string]any{}
		arr := map[int]any{}
		err := t.ForEach(func(k, v lua.Value) error {
			if len(obj)+len(arr) >= 512 {
				return command.ErrLimit
			}
			val, err := fromLua(s, v, budget, depth+1)
			if err != nil {
				return err
			}
			if k.IsInt() && k.Int() > 0 && k.Int() <= 512 && len(obj) == 0 {
				arr[int(k.Int())] = val
				return nil
			}
			if key, ok := s.ToString(k); ok && len(arr) == 0 && len(key) <= 128 && utf8.ValidString(key) {
				*budget -= len(key)
				obj[key] = val
				return nil
			}
			return command.ErrInvalid
		})
		if err != nil {
			return nil, err
		}
		if len(obj) > 0 {
			return obj, nil
		}
		list := make([]any, len(arr))
		for i, v := range arr {
			if i > len(arr) {
				return nil, command.ErrInvalid
			}
			list[i-1] = v
		}
		return list, nil
	}
	return nil, command.ErrInvalid
}
