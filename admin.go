package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/weya3701/InfraLens/internal/store"
)

// runCreateAdmin bootstraps an admin account. The password comes from
// $INFRALENS_PASSWORD (for scripts) or is prompted twice without echo.
func runCreateAdmin(url, username string) error {
	if url == "" {
		return errors.New("請以 DATABASE_URL 或 -database-url 指定資料庫")
	}
	password := os.Getenv("INFRALENS_PASSWORD")
	if password == "" {
		var err error
		if password, err = prompt("密碼："); err != nil {
			return err
		}
		again, err := prompt("再輸入一次：")
		if err != nil {
			return err
		}
		if again != password {
			return errors.New("兩次輸入的密碼不同")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := store.Open(ctx, url, latestMigration())
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := st.CreateUser(ctx, nil, store.NewUser{Username: username, DisplayName: username, Password: password, Admin: true})
	if errors.Is(err, store.ErrExists) {
		return fmt.Errorf("帳號 %s 已存在", username)
	} else if err != nil {
		return err
	}
	fmt.Printf("已建立管理員 %s（%s）\n", u.Username, u.ID)
	return nil
}

func prompt(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
