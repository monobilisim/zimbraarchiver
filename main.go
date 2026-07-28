package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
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
	flag.Parse()

	if *server == "" || *username == "" || *adminUser == "" || *password == "" {
		log.Fatal("Server, username, admin user, and password are required. Example:\n  ./zimbraArchiver -server mail.example.com:993 -username user@domain.com -admin admin@domain.com -password 'adminpass'")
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

	log.Printf("Selecting box: %s...", *inboxFolder)
	_, err = c.Select(*inboxFolder, false)
	if err != nil {
		log.Fatalf("Failed to select %s: %v", *inboxFolder, err)
	}

	cutoffDate := time.Date(time.Now().Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	log.Printf("Searching for messages before %v...", cutoffDate.Format("02-Jan-2006"))

	criteria := imap.NewSearchCriteria()
	criteria.Before = cutoffDate

	uids, err := c.UidSearch(criteria)
	if err != nil {
		log.Fatalf("Search failed: %v", err)
	}

	if len(uids) == 0 {
		log.Println("No messages found before 2026.")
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
		end := i + *batchSize
		if end > len(uids) {
			end = len(uids)
		}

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

	for year, uidsForYear := range yearUids {
		folderName := strconv.Itoa(year)
		log.Printf("Processing %d messages for year %d...", len(uidsForYear), year)

		if err := c.Create(folderName); err != nil {
			// Ignore create errors as folder might already exist
		}

		for i := 0; i < len(uidsForYear); i += *batchSize {
			end := i + *batchSize
			if end > len(uidsForYear) {
				end = len(uidsForYear)
			}

			batchUids := uidsForYear[i:end]
			seqSet := new(imap.SeqSet)
			seqSet.AddNum(batchUids...)

			if err := c.UidCopy(seqSet, folderName); err != nil {
				log.Fatalf("Failed to copy messages to %s: %v", folderName, err)
			}

			item := imap.FormatFlagsOp(imap.AddFlags, true)
			flags := []interface{}{imap.DeletedFlag}
			if err := c.UidStore(seqSet, item, flags, nil); err != nil {
				log.Fatalf("Failed to mark messages as deleted: %v", err)
			}
		}
	}

	log.Println("Expunging deleted messages from source mailbox...")
	if err := c.Expunge(nil); err != nil {
		log.Fatalf("Expunge failed: %v", err)
	}

	log.Println("Archiving process completed successfully.")
}

func dialServer(server string) (*client.Client, error) {
	c, err := client.DialTLS(server, &tls.Config{InsecureSkipVerify: true})
	if err == nil {
		return c, nil
	}

	c, err = client.Dial(server)
	if err != nil {
		return nil, err
	}

	if ok, _ := c.SupportStartTLS(); ok {
		if err := c.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
			return nil, fmt.Errorf("STARTTLS failed: %v", err)
		}
	}
	return c, nil
}
