package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	service        = "org.freedesktop.secrets"
	serviceRoot    = "/org/freedesktop/secrets"
	serviceMethods = "org.freedesktop.Secret.Service."
	collectionType = "org.freedesktop.Secret.Collection"
	itemType       = "org.freedesktop.Secret.Item"
	managedID      = "hhub-version"
	externalID     = "hhub-external-id"
	maxItemBytes   = 64 << 10
)

var (
	ErrLocked      = errors.New("credential source is locked")
	ErrMissing     = errors.New("credential source item is missing")
	ErrUnavailable = errors.New("credential source is unavailable")
	itemID         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)
)

type SecretService struct{ socket string }

func NewSecretService(socket string) (SecretService, error) {
	if !strings.HasPrefix(socket, "/run/hhub-keyring/") || filepath.Clean(socket) != socket || len(socket) > 100 {
		return SecretService{}, fmt.Errorf("invalid Secret Service socket")
	}
	return SecretService{socket: socket}, nil
}

func ValidItemID(id string) bool { return itemID.MatchString(id) }

func (s SecretService) Check(ctx context.Context) error {
	return s.withSession(ctx, func(context.Context, session) error { return nil })
}

type itemPayload struct {
	Session    dbus.ObjectPath
	Parameters []byte
	Value      []byte
	Content    string
}

type session struct {
	conn       *dbus.Conn
	collection dbus.ObjectPath
	path       dbus.ObjectPath
}

func (s SecretService) Resolve(ctx context.Context, id string, managed bool) ([]byte, error) {
	if !ValidItemID(id) {
		return nil, ErrMissing
	}
	attribute := externalID
	if managed {
		attribute = managedID
	}
	var out []byte
	err := s.withSession(ctx, func(ctx context.Context, ss session) error {
		path, err := ss.find(ctx, map[string]string{attribute: id})
		if err != nil {
			return err
		}
		out, err = ss.read(ctx, path)
		return err
	})
	return out, err
}

func (s SecretService) WriteManaged(ctx context.Context, id string, sealed []byte) error {
	if !ValidItemID(id) || len(sealed) == 0 || len(sealed) > maxItemBytes {
		return ErrUnavailable
	}
	return s.withSession(ctx, func(ctx context.Context, ss session) error {
		attrs := map[string]string{managedID: id}
		path, err := ss.find(ctx, attrs)
		if errors.Is(err, ErrMissing) {
			path, err = ss.create(ctx, attrs, sealed)
		}
		if err != nil {
			return err
		}
		actual, err := ss.read(ctx, path)
		if err != nil {
			return err
		}
		defer clear(actual)
		if !bytes.Equal(actual, sealed) {
			return ErrUnavailable
		}
		return nil
	})
}

func (s SecretService) DeleteManaged(ctx context.Context, id string) error {
	if !ValidItemID(id) || !strings.HasPrefix(id, "version-") {
		return ErrUnavailable
	}
	return s.withSession(ctx, func(ctx context.Context, ss session) error {
		attrs := map[string]string{managedID: id}
		item, err := ss.find(ctx, attrs)
		if errors.Is(err, ErrMissing) {
			return nil
		}
		if err != nil {
			return err
		}
		var prompt dbus.ObjectPath
		err = ss.conn.Object(service, item).CallWithContext(ctx, itemType+".Delete", dbus.FlagNoAutoStart).Store(&prompt)
		if err != nil && !errors.Is(sourceError(err), ErrMissing) {
			return sourceError(err)
		}
		if err == nil && prompt != "/" {
			return ErrLocked
		}
		if _, err := ss.find(ctx, attrs); errors.Is(err, ErrMissing) {
			return nil
		}
		return ErrUnavailable
	})
}

func (s SecretService) withSession(ctx context.Context, use func(context.Context, session) error) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	conn, err := connect(ctx, s.socket)
	if err != nil {
		return err
	}
	ss, err := openSession(ctx, conn)
	if err == nil {
		err = use(ctx, ss)
	}
	if closeErr := conn.Close(); closeErr != nil && err == nil {
		return ErrUnavailable
	}
	return err
}

func connect(ctx context.Context, socket string) (*dbus.Conn, error) {
	raw, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, ErrUnavailable
	}
	deadline, _ := ctx.Deadline()
	if err := raw.SetDeadline(deadline); err != nil {
		return nil, errors.Join(ErrUnavailable, raw.Close())
	}
	conn, err := dbus.NewConn(raw, dbus.WithContext(ctx))
	if err != nil {
		return nil, errors.Join(ErrUnavailable, raw.Close())
	}
	if err := conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Getuid()))}); err != nil {
		return nil, errors.Join(ErrUnavailable, conn.Close())
	}
	if err := conn.Hello(); err != nil {
		return nil, errors.Join(ErrUnavailable, conn.Close())
	}
	return conn, nil
}

func openSession(ctx context.Context, conn *dbus.Conn) (session, error) {
	s := session{conn: conn}
	bus := conn.Object(service, serviceRoot)
	if err := bus.CallWithContext(ctx, serviceMethods+"ReadAlias", dbus.FlagNoAutoStart, "login").Store(&s.collection); err != nil {
		return s, sourceError(err)
	}
	if !s.collection.IsValid() || s.collection == "/" {
		return s, ErrMissing
	}
	var locked dbus.Variant
	err := conn.Object(service, s.collection).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart,
		collectionType, "Locked").Store(&locked)
	if err != nil {
		return s, sourceError(err)
	}
	isLocked, ok := locked.Value().(bool)
	if !ok {
		return s, ErrUnavailable
	}
	if isLocked {
		return s, ErrLocked
	}
	var output dbus.Variant
	if err := bus.CallWithContext(ctx, serviceMethods+"OpenSession", dbus.FlagNoAutoStart, "plain", dbus.MakeVariant("")).Store(&output, &s.path); err != nil {
		return s, sourceError(err)
	}
	if !s.path.IsValid() || s.path == "/" {
		return s, ErrUnavailable
	}
	return s, nil
}

func (s session) find(ctx context.Context, attrs map[string]string) (dbus.ObjectPath, error) {
	var found []dbus.ObjectPath
	err := s.conn.Object(service, s.collection).CallWithContext(ctx, collectionType+".SearchItems", dbus.FlagNoAutoStart, attrs).Store(&found)
	if err != nil {
		return "", sourceError(err)
	}
	if len(found) == 0 {
		return "", ErrMissing
	}
	if len(found) != 1 || !s.contains(found[0]) {
		return "", ErrUnavailable
	}
	return found[0], nil
}

func (s session) read(ctx context.Context, path dbus.ObjectPath) ([]byte, error) {
	var out itemPayload
	if err := s.conn.Object(service, path).CallWithContext(ctx, itemType+".GetSecret", dbus.FlagNoAutoStart, s.path).Store(&out); err != nil {
		return nil, sourceError(err)
	}
	if out.Session != s.path || len(out.Parameters) != 0 || len(out.Value) == 0 || len(out.Value) > maxItemBytes {
		clear(out.Value)
		return nil, ErrUnavailable
	}
	return out.Value, nil
}

func (s session) create(ctx context.Context, attrs map[string]string, sealed []byte) (dbus.ObjectPath, error) {
	properties := map[string]dbus.Variant{
		itemType + ".Label":      dbus.MakeVariant("h-hub managed credential"),
		itemType + ".Attributes": dbus.MakeVariant(attrs),
	}
	var item, prompt dbus.ObjectPath
	payload := itemPayload{Session: s.path, Value: sealed, Content: "application/octet-stream"}
	err := s.conn.Object(service, s.collection).CallWithContext(ctx, collectionType+".CreateItem", dbus.FlagNoAutoStart, properties, payload, true).Store(&item, &prompt)
	if err != nil {
		return "", sourceError(err)
	}
	if prompt != "/" {
		return "", ErrLocked
	}
	if !s.contains(item) {
		return "", ErrUnavailable
	}
	return item, nil
}

func (s session) contains(item dbus.ObjectPath) bool {
	return item.IsValid() && strings.HasPrefix(string(item), string(s.collection)+"/")
}

func sourceError(err error) error {
	if name, ok := errors.AsType[dbus.Error](err); ok {
		switch name.Name {
		case "org.freedesktop.Secret.Error.IsLocked":
			return ErrLocked
		case "org.freedesktop.Secret.Error.NoSuchObject", "org.freedesktop.DBus.Error.UnknownObject":
			return ErrMissing
		}
	}
	return ErrUnavailable
}
