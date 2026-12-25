# The page

It is drawn from the signs of the shops, and from what happened when the customers visited. So send them out first, from the folder above. If you leave out `all` and only name one shop, the others stay dark.

```
go run . list -json visits/street.json
go run . visit -json visits all
```

Then start the page, and open http://localhost:3000. The picture for the README is at http://localhost:3000/street.svg.

```
npm install
npm run dev
```

Other sites show `app/opengraph-image.png` next to a link to the street. It is a normal picture and doesn't change by itself.
