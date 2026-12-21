package viewer

import (
	"bufio"
	"errors"
	"io"
)

// Facts are what one pass over a response body finds (review P11's index):
// whether it is one JSON value, and whether it is a GraphQL response whose
// top-level "errors" array has an entry, and how many.
type Facts struct {
	JSON, GraphQLErrors bool
	ErrorCount          int
}

// Scan reads the body once, keeping only a small buffer. Its error is a read
// error; a body that is not JSON is a fact, not an error.
func Scan(body io.Reader) (Facts, error) {
	s := scanner{in: newInput(body)}
	err := s.run()
	if errors.Is(err, errSyntax) {
		return Facts{}, nil
	}
	if err != nil {
		return Facts{}, err
	}
	return Facts{JSON: true, GraphQLErrors: s.errorCount > 0, ErrorCount: s.errorCount}, nil
}

// Format writes the body as the Response buffer shows it, streaming: a JSON
// body as Pretty indents it, anything else unchanged. isJSON is Scan's fact.
func Format(dst io.Writer, body io.Reader, isJSON bool) error {
	if !isJSON {
		_, err := io.Copy(dst, body)
		return err
	}
	out := bufio.NewWriterSize(dst, 64<<10)
	s := scanner{in: newInput(body), out: out}
	if err := s.run(); err != nil {
		if errors.Is(err, errSyntax) {
			return errors.New("viewer: body is not JSON")
		}
		return err
	}
	return out.Flush()
}

var errSyntax = errors.New("syntax")

// scanner validates one JSON value byte by byte and, when out is set, writes
// it indented exactly as json.Indent(dst, src, "", Indent) does: whitespace
// outside strings is dropped, except after the value, where it is kept.
type scanner struct {
	in      *input
	out     *bufio.Writer
	stack   []byte // open '{' and '['
	pending bool   // a container is open and nothing is written inside it yet
	// errorList is set while the value of the top-level "errors" key is
	// read; errorCount counts that array's entries.
	errorList  bool
	errorCount int
	key        []byte // the current top-level key, up to 8 bytes
}

func (s *scanner) write(c byte) {
	if s.out != nil {
		s.out.WriteByte(c)
	}
}

func (s *scanner) newline(depth int) {
	if s.out == nil {
		return
	}
	s.out.WriteByte('\n')
	for i := 0; i < depth; i++ {
		s.out.WriteString(Indent)
	}
}

// next is the next byte outside whitespace; io.EOF at the end.
func (s *scanner) next() (byte, error) {
	for {
		c, err := s.in.ReadByte()
		if err != nil {
			return 0, err
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return c, nil
		}
	}
}

// open writes the line break before the first entry of a container.
func (s *scanner) open() {
	if s.pending {
		s.pending = false
		s.newline(len(s.stack))
	}
}

func (s *scanner) run() error {
	c, err := s.next()
	if err == io.EOF {
		return errSyntax
	}
	if err != nil {
		return err
	}
	if err := s.value(c); err != nil {
		return err
	}
	// Only whitespace may follow; it is kept as it is.
	for {
		c, err := s.in.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return errSyntax
		}
		s.write(c)
	}
}

// value reads one value whose first byte is c.
func (s *scanner) value(c byte) error {
	switch {
	case c == '{' || c == '[':
		return s.container(c)
	case c == '"':
		return s.str(nil)
	case c == '-' || c >= '0' && c <= '9':
		return s.number(c)
	case c == 't':
		return s.literal("true")
	case c == 'f':
		return s.literal("false")
	case c == 'n':
		return s.literal("null")
	}
	return errSyntax
}

func (s *scanner) container(open byte) error {
	closing := byte('}')
	if open == '[' {
		closing = ']'
	}
	s.write(open)
	s.stack = append(s.stack, open)
	s.pending = true
	depth := len(s.stack)
	topObject := depth == 1 && open == '{'
	counting := s.errorList && open == '['
	s.errorList = false
	first := true
	for {
		c, err := s.next()
		if err != nil {
			return eof(err)
		}
		if c == closing && first {
			s.pending = false
			s.write(closing)
			s.stack = s.stack[:depth-1]
			return nil
		}
		if !first {
			switch c {
			case closing:
				s.newline(depth - 1)
				s.write(closing)
				s.stack = s.stack[:depth-1]
				return nil
			case ',':
				s.write(',')
				s.newline(depth)
				if c, err = s.next(); err != nil {
					return eof(err)
				}
			default:
				return errSyntax
			}
		}
		first = false
		if counting {
			s.errorCount++
		}
		s.open()
		if open == '{' {
			if c != '"' {
				return errSyntax
			}
			var key *[]byte
			if topObject {
				s.key = s.key[:0]
				key = &s.key
			}
			if err := s.str(key); err != nil {
				return err
			}
			if c, err = s.next(); err != nil {
				return eof(err)
			}
			if c != ':' {
				return errSyntax
			}
			s.write(':')
			s.write(' ')
			if c, err = s.next(); err != nil {
				return eof(err)
			}
			s.errorList = topObject && string(s.key) == "errors"
		}
		if err := s.value(c); err != nil {
			return err
		}
		s.errorList = false
	}
}

// str reads a string whose opening quote is read, keeping up to 8 bytes of
// its content in key when key is set.
func (s *scanner) str(key *[]byte) error {
	s.write('"')
	for {
		// Copy the run of ordinary bytes in the input buffer at once.
		if err := s.in.fill(); err != nil {
			return eof(err)
		}
		chunk := s.in.buf[s.in.pos:s.in.end]
		n := 0
		for n < len(chunk) && chunk[n] != '"' && chunk[n] != '\\' && chunk[n] >= 0x20 {
			n++
		}
		if n > 0 {
			if s.out != nil {
				s.out.Write(chunk[:n])
			}
			if key != nil && len(*key) <= 8 {
				*key = append(*key, chunk[:min(n, 9-len(*key))]...)
			}
			s.in.pos += n
			continue
		}
		c, err := s.in.ReadByte()
		if err != nil {
			return eof(err)
		}
		switch {
		case c == '"':
			s.write('"')
			return nil
		case c < 0x20:
			return errSyntax
		case c == '\\':
			s.write('\\')
			e, err := s.in.ReadByte()
			if err != nil {
				return eof(err)
			}
			switch e {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.write(e)
			case 'u':
				s.write('u')
				for i := 0; i < 4; i++ {
					h, err := s.in.ReadByte()
					if err != nil {
						return eof(err)
					}
					if !(h >= '0' && h <= '9' || h >= 'a' && h <= 'f' || h >= 'A' && h <= 'F') {
						return errSyntax
					}
					s.write(h)
				}
			default:
				return errSyntax
			}
			if key != nil {
				*key = append(*key, 0) // an escaped key is never "errors"
			}
			continue
		}
		s.write(c)
		if key != nil && len(*key) <= 8 {
			*key = append(*key, c)
		}
	}
}

// number reads -?(0|[1-9][0-9]*)(.[0-9]+)?([eE][+-]?[0-9]+)? from its first
// byte c, leaving the byte after it unread.
func (s *scanner) number(c byte) error {
	s.write(c)
	if c == '-' {
		var err error
		if c, err = s.in.ReadByte(); err != nil {
			return eof(err)
		}
		if c < '0' || c > '9' {
			return errSyntax
		}
		s.write(c)
	}
	digits := func(min int) (byte, error) {
		n := 0
		for {
			d, err := s.in.ReadByte()
			if err == io.EOF {
				if n < min {
					return 0, errSyntax
				}
				return 0, io.EOF
			}
			if err != nil {
				return 0, err
			}
			if d < '0' || d > '9' {
				if n < min {
					return 0, errSyntax
				}
				return d, nil
			}
			s.write(d)
			n++
		}
	}
	var d byte
	var err error
	if c == '0' {
		d, err = s.in.ReadByte()
	} else {
		d, err = digits(0)
	}
	if err == nil && d == '.' {
		s.write('.')
		d, err = digits(1)
	}
	if err == nil && (d == 'e' || d == 'E') {
		s.write(d)
		if d, err = s.in.ReadByte(); err != nil {
			return eof(err)
		}
		if d == '+' || d == '-' {
			s.write(d)
		} else if err = s.in.UnreadByte(); err != nil {
			return err
		}
		d, err = digits(1)
	}
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	return s.in.UnreadByte()
}

func (s *scanner) literal(word string) error {
	s.write(word[0])
	for i := 1; i < len(word); i++ {
		c, err := s.in.ReadByte()
		if err != nil {
			return eof(err)
		}
		if c != word[i] {
			return errSyntax
		}
		s.write(c)
	}
	return nil
}

// eof turns an end of input inside a value into a syntax error.
func eof(err error) error {
	if err == io.EOF {
		return errSyntax
	}
	return err
}

// input is a read buffer whose ReadByte inlines; bufio's does not, and the
// scanner calls it for most bytes of a body.
type input struct {
	r        io.Reader
	buf      []byte
	pos, end int
	err      error
}

func newInput(r io.Reader) *input { return &input{r: r, buf: make([]byte, 64<<10)} }

// fill reads more input when the buffer is used up.
func (in *input) fill() error {
	for in.pos == in.end {
		if in.err != nil {
			return in.err
		}
		in.pos = 0
		in.end, in.err = in.r.Read(in.buf)
	}
	return nil
}

func (in *input) ReadByte() (byte, error) {
	if in.pos < in.end {
		c := in.buf[in.pos]
		in.pos++
		return c, nil
	}
	if err := in.fill(); err != nil {
		return 0, err
	}
	c := in.buf[in.pos]
	in.pos++
	return c, nil
}

// UnreadByte steps back over the byte ReadByte returned last.
func (in *input) UnreadByte() error {
	if in.pos == 0 {
		return errors.New("viewer: nothing to unread")
	}
	in.pos--
	return nil
}
