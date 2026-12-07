package detect

import "strings"

var shortWords = map[string][]string{
	"ru": strings.Fields(`
		её ещё неё вас вам ваш будешь также через меньше завтра вчера работа
		могу может можешь знаю хочу хочешь иду хорошо ладно
		спасибо привет прив здравствуйте пока ок ага угу эх ой
		щас ща чё че норм спс пжл пж кст мб хз лол имхо оч крч ваще`),
	"en": strings.Fields(`
		today new these ok okay hi hello bye thanks please sorry yeah yes lol btw
		youtube chatgpt figma vscode api json yaml npm sql css html jira gitlab macos ios
		nginx postgres redis webhook frontend backend`),
	"pt": strings.Fields(`
		eu tu nós vocês te meu minha meus minhas teu tua nosso nossa tenho estou estamos
		quando quem nem isto aquilo aqui agora amanhã ontem coisa dia bom tudo sim
		oi olá tchau obrigado obrigada valeu beleza tá né cara gente legal`),
	"es": strings.Fields(`
		les otros ellos nosotros mis estos estas están
		hola chau gracias dale che vos sos tenés querés podés acá gente`),
}
