package notify

import (
	"context"
	"errors"
	"strings"
)

// UserEmailConfig is a channel that e-mails CON10ER users (by username) at
// their confirmed address through the system mail. The server delivers it
// itself: only users with a confirmed address who keep alarms switched on
// in their profile receive the message.
type UserEmailConfig struct {
	Users []string `json:"users"`
}

// KindUserEmail is the kind of UserEmailConfig channels.
const KindUserEmail = "user_email"

// ErrServerDelivered is returned by senders of channels the server
// delivers itself (user_email).
var ErrServerDelivered = errors.New("this channel is delivered by the server")

// Validate checks the configuration.
func (c *UserEmailConfig) Validate() error {
	if len(c.Users) == 0 {
		return errors.New("at least one user is required")
	}
	if len(c.Users) > 100 {
		return errors.New("at most 100 users are allowed")
	}
	for _, u := range c.Users {
		u = strings.TrimSpace(u)
		if u == "" || len(u) > 64 || strings.ContainsAny(u, " \r\n\t,") {
			return errors.New("users must be usernames")
		}
	}
	return nil
}

func (c *UserEmailConfig) sender(Options) Sender { return serverDelivered{} }

type serverDelivered struct{}

func (serverDelivered) Send(context.Context, Message) error { return ErrServerDelivered }

// DecodeUserEmail returns the usernames of a user_email channel.
func DecodeUserEmail(config []byte) ([]string, error) {
	ch, err := decode(KindUserEmail, config, nil)
	if err != nil {
		return nil, err
	}
	return ch.(*UserEmailConfig).Users, nil
}

// PlainText renders the body of m as the e-mail channels do (body, then
// details such as event, environment and link).
func PlainText(m Message) string { return title(m) + "\n\n" + plainText(m) }
