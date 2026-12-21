package schema_test

import (
	"fmt"

	"github.com/veloql/veloql/schema"
)

func ExampleParse() {
	data := []byte(`{"data":{"__schema":{
		"queryType":{"name":"Query"},
		"types":[
			{"kind":"OBJECT","name":"Query","fields":[
				{"name":"hello","type":{"kind":"NON_NULL","ofType":{"kind":"SCALAR","name":"String"}}}
			]},
			{"kind":"SCALAR","name":"String"}
		]
	}}}`)
	model, err := schema.Parse(data)
	if err != nil {
		panic(err)
	}
	query := model.Type(model.QueryType.Name)
	for _, field := range query.Fields {
		fmt.Println(field.Name, field.Type.String(), field.Type.Named())
	}
	// Output: hello String! String
}
