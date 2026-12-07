package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"sort"
	"strconv"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/commands"
	"github.com/emersion/go-sasl"
)

func main() {
	server := flag.String("server", "", "IMAP server address (e.g., mail.example.com:993)")
	username := flag.String("username", "", "Target user's email address")
	adminUser := flag.String("admin", "", "Admin username (e.g., admin@domain.com)")
	password := flag.String("password", "", "Admin password")
	inboxFolder := flag.String("inbox", "INBOX", "Name of the inbox folder")
	batchSize := flag.Int("batch", 500, "Number of emails to process at a time")
	limit := flag.Int("limit", 0, "Limit the number of messages to process (0 = no limit)")
	dryRun := flag.Bool("dry-run", false, "Only report what would be archived; do not change anything")
	flag.Parse()

	if *server == "" || *username == "" || *adminUser == "" || *password == "" {
		log.Fatal("Server, username, admin user, and password are required. Example:\n  ./zimbraArchiver -server mail.example.com:993 -username user@domain.com -admin admin@domain.com -password 'adminpass'")
	}
	if *batchSize <= 0 {
		log.Fatal("-batch must be greater than 0")
	}

	log.Println("Connecting to IMAP server...")
	c, err := dialServer(*server)
	if err != nil {
		log.Fatalf("Failed to connect: %v", err)
	}
	defer c.Logout()

	log.Println("Logging in via impersonation...")
	saslClient := sasl.NewPlainClient(*username, *adminUser, *password)

	if err := c.Authenticate(saslClient); err != nil {
		log.Fatalf("Failed to impersonate %s as %s: %v", *username, *adminUser, err)
	}

	// UID EXPUNGE (from UIDPLUS) lets us permanently remove only the messages
	// we copied. Without it the only option is a plain EXPUNGE, which would
	// also remove any message the user had flagged \Deleted, so refuse to run.
	if !*dryRun {
		ok, err := c.Support("UIDPLUS")
		if err != nil {
			log.Fatalf("Failed to read server capabilities: %v", err)
		}
		if !ok {
			log.Fatal("Server does not support UIDPLUS (UID EXPUNGE); refusing to run because a plain EXPUNGE could remove unrelated messages")
		}
	}

	log.Printf("Selecting box: %s...", *inboxFolder)
	// In dry-run mode the folder is opened read-only (EXAMINE).
	if _, err := c.Select(*inboxFolder, *dryRun); err != nil {
		log.Fatalf("Failed to select %s: %v", *inboxFolder, err)
	}

	cutoffDate := time.Date(time.Now().Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	log.Printf("Searching for messages before %v...", cutoffDate.Format("02-Jan-2006"))

	criteria := imap.NewSearchCriteria()
	criteria.Before = cutoffDate
	// Leave messages the user already marked as deleted where they are.
	criteria.WithoutFlags = []string{imap.DeletedFlag}

	uids, err := c.UidSearch(criteria)
	if err != nil {
		log.Fatalf("Search failed: %v", err)
	}

	if len(uids) == 0 {
		log.Printf("No messages found before %d.", cutoffDate.Year())
		return
	}

	if *limit > 0 && len(uids) > *limit {
		log.Printf("Found %d messages, but limiting to %d as requested.", len(uids), *limit)
		uids = uids[:*limit]
	}

	log.Printf("Found %d messages to archive.", len(uids))

	yearUids := make(map[int][]uint32)

	log.Println("Fetching message years...")
	for i := 0; i < len(uids); i += *batchSize {
		end := min(i+*batchSize, len(uids))

		seqSet := new(imap.SeqSet)
		seqSet.AddNum(uids[i:end]...)

		items := []imap.FetchItem{imap.FetchInternalDate}
		messages := make(chan *imap.Message, *batchSize)
		done := make(chan error, 1)

		go func() {
			done <- c.UidFetch(seqSet, items, messages)
		}()

		for msg := range messages {
			year := msg.InternalDate.Year()
			yearUids[year] = append(yearUids[year], msg.Uid)
		}

		if err := <-done; err != nil {
			log.Fatalf("Fetch failed: %v", err)
		}
	}

	years := make([]int, 0, len(yearUids))
	for year := range yearUids {
		years = append(years, year)
	}
	sort.Ints(years)

	if *dryRun {
		log.Println("Dry run: no changes will be made.")
		for _, year := range years {
			exists, err := mailboxExists(c, strconv.Itoa(year))
			if err != nil {
				log.Fatalf("Failed to check folder %d: %v", year, err)
			}
			state := "will be created"
			if exists {
				state = "already exists"
			}
			log.Printf("  %d: %d messages (folder %s)", year, len(yearUids[year]), state)
		}
		return
	}

	for _, year := range years {
		uidsForYear := yearUids[year]
		folderName := strconv.Itoa(year)
		log.Printf("Processing %d messages for year %d...", len(uidsForYear), year)

		if err := ensureFolder(c, folderName); err != nil {
			log.Fatalf("Folder %s is not usable: %v", folderName, err)
		}

		for i := 0; i < len(uidsForYear); i += *batchSize {
			end := min(i+*batchSize, len(uidsForYear))

			seqSet := new(imap.SeqSet)
			seqSet.AddNum(uidsForYear[i:end]...)

			if err := c.UidCopy(seqSet, folderName); err != nil {
				log.Fatalf("Failed to copy messages to %s: %v", folderName, err)
			}

			item := imap.FormatFlagsOp(imap.AddFlags, true)
			flags := []interface{}{imap.DeletedFlag}
			if err := c.UidStore(seqSet, item, flags, nil); err != nil {
				log.Fatalf("Failed to mark messages as deleted: %v", err)
			}

			if err := uidExpunge(c, seqSet); err != nil {
				log.Fatalf("Failed to expunge archived messages: %v", err)
			}
		}
	}

	log.Println("Archiving process completed successfully.")
}

// ensureFolder makes sure the folder exists, creating it if needed, and
// subscribes to it so that IMAP clients show it.
func ensureFolder(c *client.Client, name string) error {
	exists, err := mailboxExists(c, name)
	if err != nil {
		return fmt.Errorf("checking whether it exists: %w", err)
	}

	if !exists {
		if err := c.Create(name); err != nil {
			// CREATE also fails when the folder already exists (for example
			// if it was created meanwhile), so check again before giving up.
			exists, checkErr := mailboxExists(c, name)
			if checkErr != nil || !exists {
				return fmt.Errorf("creating it: %w", err)
			}
		} else {
			log.Printf("Created folder %s.", name)
		}
	}

	if err := c.Subscribe(name); err != nil {
		// Not fatal: the messages are still archived, the folder just may not
		// show up in some clients until the user subscribes to it.
		log.Printf("Warning: failed to subscribe to folder %s: %v", name, err)
	}
	return nil
}

// mailboxExists reports whether a selectable mailbox with exactly this name exists.
func mailboxExists(c *client.Client, name string) (bool, error) {
	ch := make(chan *imap.MailboxInfo, 10)
	done := make(chan error, 1)
	go func() {
		done <- c.List("", name, ch)
	}()

	found, noSelect := false, false
	for info := range ch {
		if info.Name != name {
			continue
		}
		found = true
		for _, attr := range info.Attributes {
			if attr == imap.NoSelectAttr {
				noSelect = true
			}
		}
	}
	if err := <-done; err != nil {
		return false, err
	}
	if noSelect {
		return false, fmt.Errorf("%s exists but cannot hold messages (\\Noselect)", name)
	}
	return found, nil
}

// expungeSet is the EXPUNGE command with a sequence set argument; wrapped in
// commands.Uid it becomes UID EXPUNGE (RFC 4315, UIDPLUS).
type expungeSet struct {
	SeqSet *imap.SeqSet
}

func (cmd *expungeSet) Command() *imap.Command {
	return &imap.Command{Name: "EXPUNGE", Arguments: []interface{}{cmd.SeqSet}}
}

// uidExpunge permanently removes only the given UIDs (if they are flagged
// \Deleted), leaving any other \Deleted messages in the folder untouched.
func uidExpunge(c *client.Client, uids *imap.SeqSet) error {
	if c.State() != imap.SelectedState {
		return client.ErrNoMailboxSelected
	}
	status, err := c.Execute(&commands.Uid{Cmd: &expungeSet{SeqSet: uids}}, nil)
	if err != nil {
		return err
	}
	return status.Err()
}

func dialServer(server string) (*client.Client, error) {
	c, tlsErr := client.DialTLS(server, &tls.Config{InsecureSkipVerify: true})
	if tlsErr == nil {
		return c, nil
	}

	c, err := client.Dial(server)
	if err != nil {
		return nil, fmt.Errorf("TLS connection failed (%v), plain connection failed: %w", tlsErr, err)
	}

	// Never authenticate over an unencrypted connection: the admin password
	// would be sent in clear text.
	ok, err := c.SupportStartTLS()
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("TLS connection failed (%v), reading capabilities failed: %w", tlsErr, err)
	}
	if !ok {
		c.Close()
		return nil, fmt.Errorf("TLS connection failed (%v) and the server does not offer STARTTLS; refusing to send credentials unencrypted", tlsErr)
	}
	if err := c.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
		c.Close()
		return nil, fmt.Errorf("STARTTLS failed: %w", err)
	}
	return c, nil
}
