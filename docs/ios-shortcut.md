# forward bank texts from an iphone

this sends texts you choose to your own finch. apple changes the names of these buttons sometimes. the steps below have not been tested on a phone yet.

you need your finch url and your `FINCH_API_TOKEN`. the shortcut stores the token, so do not share the shortcut.

1. open shortcuts, then automation, then **+**, then **message**
2. choose when it runs: the sender is your bank, or the message contains your currency, such as `GHS`. matching on the sender is safer, because a word match also sends texts from friends
3. choose **run immediately**, and turn **notify when run** off if you do not want an alert each time
4. add **get contents of url**:
   - url: `https://your-finch.example/alerts`
   - method: `POST`
   - headers: `Authorization` set to `Bearer` followed by a space and your token
   - request body: json, with `text` set to the message content and `sender` set to the message sender
5. make one for each bank

then tell finch which bank each sender is:

```sh
curl -X PUT -H "Authorization: Bearer $FINCH_API_TOKEN" \
  -d '{"sender":"MyBank","bank":"uk-bank"}' https://your-finch.example/senders
```

a bank can have several senders. see what finch read:

```sh
curl -H "Authorization: Bearer $FINCH_API_TOKEN" https://your-finch.example/alerts
curl -H "Authorization: Bearer $FINCH_API_TOKEN" https://your-finch.example/accounts
```

finch skips the same text if it arrives again within 10 minutes. later repeats are kept and flagged, because two payments can read the same. original texts are deleted after 30 days.
